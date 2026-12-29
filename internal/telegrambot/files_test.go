package telegrambot_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/telegram/bot"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/files"
)

func picture(t *testing.T, n int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, n, n))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// linked makes Ann known in her private chat, which takes one message.
func (w *world) linked() *bot.User {
	w.t.Helper()
	ann := user(1, "Ann")
	var u struct{ ID string }
	w.admin.Want(201, "POST", "/api/v1/users", map[string]any{"username": "ann", "roles": []string{"viewer"}, "password": apptest.AdminPassword}, &u)
	w.admin.Want(204, "PUT", "/api/v1/spaces/"+w.orbit.ID+"/members/"+u.ID, map[string]string{"role": "contributor"}, nil)
	var code struct{ Code string }
	w.SignIn("ann", apptest.AdminPassword).Want(200, "POST", "/api/v1/me/chat-accounts/codes", nil, &code)
	w.push(w.message(ann, 1, "/link "+code.Code))
	w.said(1, 1)
	return ann
}

// photo is a picture as Telegram sends it: in several sizes.
func (w *world) photo(size int) []bot.PhotoSize {
	id := func(n int) string { return w.tg.AddFile("photo.png", picture(w.t, n), 0) }
	large, small := id(size), id(1)
	return []bot.PhotoSize{{FileID: small, FileUniqueID: "s" + small, Width: 1, Height: 1}, {FileID: large, FileUniqueID: "l" + large, Width: size, Height: size}, {FileID: small, FileUniqueID: "m" + small, Width: 2, Height: 2}}
}

func (w *world) stored() (out []string) {
	w.t.Helper()
	rows, err := w.Store.Read().QueryContext(w.t.Context(), `SELECT m.external_id || ' ' || f.name || ' ' || f.state || ' ' || f.reason || ' ' || f.width FROM files f JOIN message_files mf ON mf.file_id = f.id
		JOIN conversation_messages m ON m.seq = mf.message ORDER BY m.seq, mf.position`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, strings.TrimSpace(s))
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// An album in a private chat is one request, however it arrives.
func TestAlbum(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	ann := w.linked()
	var first *bot.Message
	piece := func(album string, size int, caption string) {
		m := w.message(ann, 1, "")
		m.MediaGroupID, m.Photo, m.Caption = album, w.photo(size), caption
		if first == nil {
			first = m
		}
		w.push(m)
		if size == 11 {
			w.tg.PushUpdate(bot.Update{Message: m}) // Telegram sends it again
		}
	}
	piece("a", 10, "")
	piece("a", 11, "")
	time.Sleep(700 * time.Millisecond) // the second batch
	piece("a", 12, "what are these?")
	piece("a", 13, "")
	piece("a", 14, "")
	w.said(1, 2)
	turn := w.brain.Last()
	if len(w.brain.Turns()) != 1 || len(turn.Images) != 5 || !strings.Contains(turn.Prompt, "what are these?") {
		t.Fatalf("%d turns, %d pictures: %s", len(w.brain.Turns()), len(turn.Images), turn.Prompt)
	}
	want := []string{}
	for i := range 5 {
		want = append(want, fmt.Sprintf("%d photo.jpg stored  %d", first.MessageID, 10+i))
	}
	if got := w.stored(); !slices.Equal(got, want) {
		t.Errorf("stored %q, want %q", got, want)
	}
	// One that comes after the answer is kept with the message, without another.
	piece("a", 15, "")
	apptest.Eventually(t, "the late picture", func() bool { return len(w.stored()) == 6 && strings.Contains(w.stored()[5], files.Stored) })
	w.push(w.message(ann, 1, "and all of them?"))
	w.said(1, 3)
	time.Sleep(100 * time.Millisecond)
	if n := len(w.tg.Messages(1)); n != 3 || len(w.brain.Turns()) != 2 {
		t.Errorf("%d messages, %d turns", n, len(w.brain.Turns()))
	}
	if n := strings.Count(w.brain.Last().Prompt, `"name":"photo.jpg"`); n != 6 {
		t.Errorf("the next request knows %d pictures", n)
	}
}

// A caption on a later picture does not lift the hourly limit.
func TestAlbumKeepsTheLimit(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	ann := w.linked()
	w.admin.Put(200, "/api/v1/settings/assistant", map[string]any{"enabled": true, "binary": "", "auth": "host_login", "model": "", "system_prompt": "", "timeout_seconds": 60, "max_turns": 10, "max_cost_usd": 1,
		"concurrency": 4, "max_context_chars": 60000, "max_answer_chars": 12000, "person_hourly_limit": 1, "space_hourly_limit": 0, "summarize_long_talks": true}, nil)
	for i, caption := range []string{"", "what are these?"} {
		m := w.message(ann, 1, "")
		m.MediaGroupID, m.Photo, m.Caption = "a", w.photo(10+i), caption
		w.push(m)
	}
	if got := w.said(1, 2).Text; !strings.Contains(got, "asked a lot") || len(w.brain.Turns()) != 0 {
		t.Errorf("%q, %d turns", got, len(w.brain.Turns()))
	}
}

// No caption is lost: two before the answer are one request, one that comes
// after it has started is a request of its own, about the album.
func TestAlbumCaptions(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	ann := w.linked()
	piece := func(size int, caption string) *bot.Message {
		m := w.message(ann, 1, "")
		m.MediaGroupID, m.Photo, m.Caption = "a", w.photo(size), caption
		w.push(m)
		return m
	}
	piece(10, "the first")
	piece(11, "the second")
	w.said(1, 2)
	if prompt := w.brain.Last().Prompt; !strings.Contains(prompt, "the first\\nthe second") {
		t.Errorf("before the answer: %s", prompt)
	}
	late := piece(12, "the late one")
	w.tg.PushUpdate(bot.Update{Message: late}) // Telegram sends it again
	w.said(1, 3)
	time.Sleep(200 * time.Millisecond)
	turn := w.brain.Last()
	_, request, _ := strings.Cut(turn.Prompt, "The current request")
	if len(w.brain.Turns()) != 2 || len(w.tg.Messages(1)) != 3 || !strings.Contains(request, "the late one") || len(turn.Images) != 3 {
		t.Errorf("%d turns, %d pictures: %s", len(w.brain.Turns()), len(turn.Images), turn.Prompt)
	}
}

// A caption whose words are part of an earlier one is a caption of its own, and
// one that was answered late is not said again with the album.
func TestAlbumCaptionsByLines(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	ann := w.linked()
	piece := func(size int, caption string) *bot.Message {
		m := w.message(ann, 1, "")
		m.MediaGroupID, m.Photo, m.Caption = "a", w.photo(size), caption
		w.push(m)
		return m
	}
	piece(10, "the first one")
	piece(11, "the first")
	w.said(1, 2)
	if prompt := w.brain.Last().Prompt; !strings.Contains(prompt, "the first one\\nthe first") {
		t.Errorf("before the answer: %s", prompt)
	}
	late := piece(12, "the late one")
	w.said(1, 3)

	// As after a crash: the request of the album is queued again, and Telegram
	// sends the late caption once more.
	album := func(query string, into ...any) {
		t.Helper()
		if err := w.Store.Write().QueryRowContext(t.Context(), query+` WHERE dedupe_key LIKE '%:album:%' AND dedupe_key NOT LIKE '%:caption:%' AND dedupe_key NOT LIKE '%:late:%' RETURNING request`).Scan(into...); err != nil {
			t.Fatal(err)
		}
	}
	var request string
	album(`UPDATE invocations SET state = 'queued', next_attempt_at = 9000000000000`, &request)
	w.tg.PushUpdate(bot.Update{Message: late})
	time.Sleep(500 * time.Millisecond)
	album(`UPDATE invocations SET state = state`, &request)
	if strings.Contains(request, "the late one") {
		t.Errorf("said twice: %s", request)
	}
}

// A backquote in a title does not take the names of the files out of code.
func TestTaskTitleWithBackquote(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	ann := w.linked()
	m := w.message(ann, 1, "")
	m.Caption, m.CaptionEntities, m.Photo = "/task Fix the ` sign", []bot.MessageEntity{{Type: "bot_command", Length: 5}}, w.photo(9)
	w.push(m)
	if got := w.said(1, 2).Text; !strings.Contains(got, "waits for review.\n\nFiles: ") {
		t.Errorf("%q", got)
	}
}

func TestKindsOfFiles(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	ann, sent := w.linked(), 1
	ask := func(change func(m *bot.Message)) (string, string) {
		t.Helper()
		m := w.message(ann, 1, "")
		change(m)
		w.push(m)
		sent++
		answer := w.said(1, sent).Text
		_, request, _ := strings.Cut(w.brain.Last().Prompt, "The current request")
		return answer, request
	}
	id := w.tg.AddFile("x.bin", []byte("some words"), 0)
	for name, change := range map[string]func(m *bot.Message){
		"notes.txt": func(m *bot.Message) {
			m.Document = &bot.Document{FileID: id, FileUniqueID: "d", FileName: "notes.txt", FileSize: 10}
		},
		"voice.ogg": func(m *bot.Message) { m.Voice = &bot.Voice{FileID: id, FileUniqueID: "v", FileSize: 10} },
		"song.mp3":  func(m *bot.Message) { m.Audio = &bot.Audio{FileID: id, FileUniqueID: "a", FileName: "song.mp3"} },
		"demo.mp4":  func(m *bot.Message) { m.Video = &bot.Video{FileID: id, FileUniqueID: "f", FileName: "demo.mp4"} },
	} {
		if answer, request := ask(change); strings.Contains(answer, "Not taken") || !strings.Contains(request, `"name":"`+name+`"`) || strings.Contains(request, "not_available") {
			t.Errorf("%s: %q, %s", name, answer, request)
		}
	}
	// Telegram does not give bots more than 20 MB, so it is not even asked.
	before := len(w.tg.Calls("getFile"))
	answer, request := ask(func(m *bot.Message) {
		m.Caption = "look"
		m.Video = &bot.Video{FileID: w.tg.AddFile("big.mp4", nil, 30<<20), FileUniqueID: "b", FileName: "big.mp4", FileSize: 30 << 20}
	})
	if !strings.Contains(answer, "Not taken along: big.mp4 (Telegram gives bots files of at most 20 MB)") || !strings.Contains(request, "platform_limit") || len(w.tg.Calls("getFile")) != before {
		t.Errorf("%q, %s", answer, request)
	}
	// A size that Telegram did not say.
	if answer, _ = ask(func(m *bot.Message) {
		m.Document = &bot.Document{FileID: w.tg.AddFile("huge.zip", nil, 30<<20), FileUniqueID: "h", FileName: "huge.zip"}
	}); !strings.Contains(answer, "at most 20 MB") {
		t.Errorf("%q", answer)
	}
	// Trouble that passes.
	w.tg.FailNext("getFile", 500, "Internal Server Error", 0)
	w.tg.FailNext("getFile", 429, "Too Many Requests: retry after 1", 1)
	if answer, _ = ask(func(m *bot.Message) { m.Photo = w.photo(8) }); strings.Contains(answer, "Not taken") || len(w.brain.Last().Images) == 0 {
		t.Errorf("not tried again: %q", answer)
	}
}

// In a group the picture is in the message replied to, or with the command.
func TestGroupFiles(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	ann, ben := user(1, "Ann"), user(2, "Ben")
	broken := w.message(ben, group, "")
	broken.Photo = w.photo(9)
	w.push(broken)
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Fix it", "") })
	m := w.message(ann, group, "@spacemate_bot make a task of this")
	m.ReplyToMessage = broken
	w.push(m)
	w.said(group, 1)
	if n := len(w.brain.Last().Images); n != 1 || !strings.Contains(w.brain.Last().Images[0].Label, `"author":"Ben"`) {
		t.Errorf("%d pictures", n)
	}
	c := w.message(ann, group, "")
	c.Caption, c.CaptionEntities, c.Photo = "/task The page is empty", []bot.MessageEntity{{Type: "bot_command", Length: 5}}, w.photo(9)
	w.push(c)
	w.said(group, 2)
	for _, key := range []string{"ORB-1", "ORB-2"} {
		var d struct{ Files []files.File }
		w.admin.Want(200, "GET", "/api/v1/tasks/"+key, nil, &d)
		if len(d.Files) != 1 || d.Files[0].Width != 9 {
			t.Errorf("%s has %+v", key, d.Files)
		}
	}
}
