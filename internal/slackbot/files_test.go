package slackbot_test

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/slackbot/slacktest"
)

func picture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// stored returns the state of every file by its name.
func (w *world) stored() map[string]string {
	w.t.Helper()
	rows, err := w.Store.Read().QueryContext(w.t.Context(), `SELECT name, state || CASE WHEN reason = '' THEN '' ELSE ' ' || reason END, source_ref FROM files`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var name, state, ref string
		if err := rows.Scan(&name, &state, &ref); err != nil {
			w.t.Fatal(err)
		}
		if _, twice := out[name]; twice {
			w.t.Errorf("%s is stored twice", name)
		}
		if !strings.HasPrefix(state, files.Waiting) && ref != "" {
			w.t.Errorf("%s is %s and keeps its address", name, state)
		}
		out[name] = state
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

func with(m slacktest.Msg, list ...slacktest.File) slacktest.Msg {
	m.Files = list
	return m
}

func (w *world) taskFiles(key string) (names []string) {
	w.t.Helper()
	var d struct{ Files []files.File }
	w.admin.Want(200, "GET", "/api/v1/tasks/"+key, nil, &d)
	for _, f := range d.Files {
		names = append(names, f.Name)
	}
	return names
}

func names(t *apptest.Turn) (out []string) {
	for _, i := range t.Images {
		_, rest, _ := strings.Cut(i.Label, `"name":"`)
		name, _, _ := strings.Cut(rest, `"`)
		out = append(out, name)
	}
	return out
}

// The event is acknowledged before anything is downloaded, and the same event
// again stores nothing again.
func TestMentionWithFiles(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Fix it", "") })
	shot := w.slack.Upload("F1", "shot.png", picture(t))
	release := w.slack.Hold("F1")
	defer release()
	m := with(w.msg(1, sarah, "<@UBOT> make a task of this", 0), shot)
	if !w.slack.Mention(dev, m) {
		t.Fatal("not acknowledged while the download waits")
	}
	apptest.Eventually(t, "the download", func() bool { return w.slack.Fetched("F1") == 1 })
	if !w.slack.Event(map[string]any{"type": "app_mention", "user": m.User, "text": m.Text, "ts": m.TS, "channel": dev, "files": m.Files}) {
		t.Error("the second event was not acknowledged")
	}
	release()
	p := w.posts(1)[0]
	if strings.Contains(p.Text, "Not taken") {
		t.Errorf("answered %q", p.Text)
	}
	if got := w.stored(); len(got) != 1 || got["shot.png"] != files.Stored || w.slack.Fetched("F1") != 1 {
		t.Errorf("%v, fetched %d times", got, w.slack.Fetched("F1"))
	}
	if got := names(w.brain.Last()); !slices.Equal(got, []string{"shot.png"}) {
		t.Errorf("saw %v", got)
	}
	if got := w.taskFiles("ORB-1"); !slices.Equal(got, []string{"shot.png"}) {
		t.Errorf("the task has %v", got)
	}
}

// Slack may leave the files out of a mention: then the message is read.
func TestMentionThatDoesNotNameItsFiles(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.slack.Say(dev, with(w.msg(1, sarah, "<@UBOT> what is this?", 0), w.slack.Upload("F1", "shot.png", picture(t))))
	w.slack.Event(map[string]any{"type": "app_mention", "user": sarah, "text": "<@UBOT> what is this?", "ts": w.ts(1), "channel": dev})
	w.posts(1)
	if got := names(w.brain.Last()); !slices.Equal(got, []string{"shot.png"}) {
		t.Errorf("saw %v", got)
	}
}

// A mention under a discussion fetches the files of the thread: the newest ten,
// and only when somebody asks.
func TestThreadFiles(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.slack.Say(dev, with(w.msg(1, max, "", 0), w.slack.Upload("F01", "f01.txt", []byte("oldest"))))
	for i := 2; i <= 11; i++ {
		id := "F" + w.ts(i)
		w.slack.Say(dev, with(w.msg(i, max, "look", 1), w.slack.Upload(id, "f"+w.ts(i)[len(w.ts(i))-2:]+".txt", []byte("x"))))
	}
	w.slack.Mention(dev, w.msg(20, sarah, "<@UBOT> what is this about?", 1))
	p := w.posts(1)[0]
	got := w.stored()
	if len(got) != 11 || got["f01.txt"] != "refused thread_limit" || got["f02.txt"] != files.Stored || got["f11.txt"] != files.Stored {
		t.Errorf("%v", got)
	}
	if !strings.Contains(p.Text, "Not taken along: `f01.txt` (only the newest 10 files") {
		t.Errorf("answered %q", p.Text)
	}
	// It is said once, and nothing is fetched twice.
	w.slack.Mention(dev, with(w.msg(21, sarah, "<@UBOT> and this?", 1), w.slack.Upload("FNEW", "new.txt", []byte("new"))))
	if p := w.posts(2)[1]; strings.Contains(p.Text, "Not taken") {
		t.Errorf("again: %q", p.Text)
	}
	if n := w.slack.Fetched("F" + w.ts(5)); n != 1 {
		t.Errorf("fetched %d times", n)
	}
	if before, _ := discussion(w.brain.Last().Prompt); !strings.Contains(before, "(no text, only files)") || !strings.Contains(before, `"not_available":"refused: thread_limit"`) {
		t.Errorf("prompt: %s", before)
	}
}

// Without the permission all else works, and the person hears why.
func TestWithoutFilesScope(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.slack.Scopes = "app_mentions:read,chat:write,users:read,channels:history"
	for _, on := range []bool{false, true} { // connects again
		w.admin.Put(200, "/api/v1/settings/slack", map[string]any{"enabled": on}, nil)
	}
	apptest.Eventually(t, "the missing permission", func() bool {
		return slices.Contains(w.Slack.Status().Missing, "files:read") && w.Slack.Status().State == "connected" && w.slack.Connected()
	})
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Fix it", "") })
	w.slack.Mention(dev, with(w.msg(1, sarah, "<@UBOT> make a task of this", 0), w.slack.Upload("F1", "shot.png", picture(t))))
	if p := w.posts(1)[0]; !strings.Contains(p.Text, "ORB-1") || !strings.Contains(p.Text, "Not taken along: `shot.png`") || !strings.Contains(p.Text, "files:read") {
		t.Errorf("answered %q", p.Text)
	}
	if w.slack.Fetched("F1") != 0 || !strings.Contains(w.brain.Last().Prompt, `"not_available":"failed: no_permission"`) {
		t.Errorf("fetched %d times; prompt %s", w.slack.Fetched("F1"), w.brain.Last().Prompt)
	}
}

// The token stays with Slack: nothing is fetched from anywhere else, also not
// after a redirect.
func TestFilesFromElsewhere(t *testing.T) {
	t.Parallel()
	w := setup(t)
	var calls atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer other.Close()
	moved, signIn := w.slack.Upload("F1", "moved.txt", []byte("x")), w.slack.Upload("F2", "same.txt", []byte("same host"))
	w.slack.Redirect("F1", other.URL+"/?redir=%2Ffiles%2FF1")
	w.slack.Upload("F3", "real", []byte("same host"))
	w.slack.Redirect("F2", "/files/F3")
	m := with(w.msg(1, sarah, "<@UBOT> look", 0), moved, signIn,
		slacktest.File{ID: "F4", Name: "drive.txt", External: true, URL: other.URL + "/drive"},
		slacktest.File{ID: "F5", Name: "fake.txt", URL: other.URL + "/fake"},
		slacktest.File{ID: "F6", Name: "link.txt", Mode: "external", URL: other.URL + "/link"})
	w.slack.Mention(dev, m)
	p := w.posts(1)[0]
	want := map[string]string{"moved.txt": "failed no_permission", "same.txt": files.Stored, "drive.txt": "refused external", "fake.txt": "refused external", "link.txt": "refused external"}
	got := w.stored()
	for name, state := range want {
		if got[name] != state {
			t.Errorf("%s: %q, want %q", name, got[name], state)
		}
	}
	if calls.Load() != 0 {
		t.Errorf("the other server was asked %d times", calls.Load())
	}
	if !strings.Contains(p.Text, "`drive.txt` (it is not stored in Slack") {
		t.Errorf("answered %q", p.Text)
	}
}

// Whoever has no access here stores nothing.
func TestNoAccessNoDownload(t *testing.T) {
	t.Parallel()
	w := setup(t)
	f := w.slack.Upload("F1", "shot.png", picture(t))
	w.slack.Mention(dev, with(w.msg(1, guest, "<@UBOT> look", 0), f))
	w.slack.Mention("C0OTHER", with(w.msg(2, sarah, "<@UBOT> look", 0), f))
	w.slack.Message("D0MAX", "im", with(w.msg(3, max, "look", 0), f))
	w.slack.Shortcut(dev, guest, with(w.msg(4, max, "look", 0), f))
	w.posts(4)
	if n := w.slack.Fetched("F1"); n != 0 {
		t.Errorf("fetched %d times", n)
	}
}

// A direct message may be only a picture.
func TestDirectMessageWithFiles(t *testing.T) {
	t.Parallel()
	w := setup(t)
	var u struct{ ID string }
	w.admin.Want(201, "POST", "/api/v1/users", map[string]any{"username": "sarah", "roles": []string{"viewer"}, "password": apptest.AdminPassword}, &u)
	w.admin.Want(204, "PUT", "/api/v1/spaces/"+w.orbit.ID+"/members/"+u.ID, map[string]string{"role": "contributor"}, nil)
	var code struct{ Code string }
	w.SignIn("sarah", apptest.AdminPassword).Want(200, "POST", "/api/v1/me/chat-accounts/codes", nil, &code)
	w.slack.Message("D0SARAH", "im", w.msg(1, sarah, "link "+code.Code, 0))
	w.posts(1)
	m := with(w.msg(2, sarah, "", 0), w.slack.Upload("F1", "shot.png", picture(t)))
	m.Sub = "file_share"
	w.slack.Break("F1", 2) // it is tried again
	w.slack.Message("D0SARAH", "im", m)
	w.posts(2)
	turn := w.brain.Last()
	if _, request := discussion(turn.Prompt); !slices.Equal(names(turn), []string{"shot.png"}) || !strings.Contains(request, "(no text, only files)") {
		t.Errorf("saw %v, %s", names(turn), request)
	}
}

// The shortcut takes the files of the message, also without the assistant.
func TestShortcutTakesFiles(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Fix the login", "") })
	m := with(w.msg(2, max, "This is how it looks", 1), w.slack.Upload("F1", "shot.png", picture(t)))
	w.slack.Say(dev, with(w.msg(1, max, "Login fails", 0), w.slack.Upload("F0", "log.txt", []byte("log"))))
	w.slack.Say(dev, m)
	w.slack.Shortcut(dev, sarah, m)
	w.posts(1)
	if got := w.taskFiles("ORB-1"); !slices.Equal(got, []string{"shot.png"}) || w.slack.Fetched("F1") != 1 {
		t.Errorf("with the assistant: %v, fetched %d times", got, w.slack.Fetched("F1"))
	}
	w.assistant(map[string]any{"enabled": false})
	only := with(w.msg(3, max, "", 0), w.slack.Upload("F2", "screen.png", picture(t)), w.slack.Upload("F3", "gone.txt", nil))
	w.slack.Redirect("F3", "https://example.com/")
	w.slack.Say(dev, only)
	w.slack.Shortcut(dev, max, only)
	p := w.posts(2)[1]
	if got := w.taskFiles("ORB-2"); !slices.Equal(got, []string{"screen.png"}) || !strings.Contains(p.Text, "Look at screen.png") || !strings.Contains(p.Text, "Not taken along: `gone.txt`") {
		t.Errorf("without: %v, %q", got, p.Text)
	}
}

// In a channel shared with another organization Slack only says the ID.
func TestFileWithoutAddress(t *testing.T) {
	t.Parallel()
	w := setup(t)
	f := w.slack.Upload("F1", "shared.png", picture(t))
	f.URL = ""
	w.slack.Mention(dev, with(w.msg(1, sarah, "<@UBOT> look", 0), f, slacktest.File{ID: "F2", Name: "deleted.png"}))
	w.posts(1)
	if got := w.stored(); got["shared.png"] != files.Stored || got["deleted.png"] != "failed gone" {
		t.Errorf("%v", got)
	}
}

// A restart in the middle of a download fetches what is missing.
func TestRestartWhileFetching(t *testing.T) {
	t.Parallel()
	w := setup(t)
	done, held := w.slack.Upload("F1", "done.png", picture(t)), w.slack.Upload("F2", "held.png", picture(t))
	release := w.slack.Hold("F2")
	defer release()
	w.slack.Mention(dev, with(w.msg(1, sarah, "<@UBOT> look", 0), done, held))
	apptest.Eventually(t, "the first download", func() bool { return w.stored()["done.png"] == files.Stored && w.slack.Fetched("F2") == 1 })
	w.Restart()
	if got := w.stored()["held.png"]; got != files.Waiting {
		t.Errorf("after the restart: %s", got)
	}
	release()
	w.Work()
	w.posts(1)
	if got := names(w.brain.Last()); !slices.Equal(got, []string{"done.png", "held.png"}) || w.slack.Fetched("F1") != 1 {
		t.Errorf("saw %v, fetched the first %d times", got, w.slack.Fetched("F1"))
	}
}

// A download that never ends does not keep the answer.
func TestDownloadDeadline(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.assistant(map[string]any{"timeout_seconds": 10}) // half of it is for the files
	defer w.slack.Hold(w.slack.Upload("F1", "slow.png", picture(t)).ID)()
	began := time.Now()
	w.slack.Mention(dev, with(w.msg(1, sarah, "<@UBOT> look", 0), slacktest.File{ID: "F1", Name: "slow.png", Size: 10, URL: strings.TrimSuffix(w.slack.URL(), "api/") + "files/F1"}))
	// Longer than posts waits and than the request may take: a busy machine must
	// not matter. That the files got only their half shows in what is said.
	for time.Since(began) < 30*time.Second && len(w.slack.Posts()) == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	p := w.posts(1)[0]
	if took := time.Since(began); took > 30*time.Second || !strings.Contains(p.Text, "I do not know.") || !strings.Contains(p.Text, "took too long") {
		t.Errorf("after %v: %q", took, p.Text)
	}
	if got := w.stored(); got["slow.png"] != "failed too_slow" {
		t.Errorf("%v", got)
	}
}
