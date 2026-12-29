package discordbot_test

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

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
	"github.com/aurimasniekis/go-spacemate/internal/files"
)

func picture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func with(m discord.Message, list ...discord.Attachment) discord.Message {
	m.Attachments = list
	return m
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

func (w *world) taskFiles(key string) (names []string) {
	w.t.Helper()
	var d struct{ Files []files.File }
	w.admin.Want(200, "GET", "/api/v1/tasks/"+key, nil, &d)
	for _, f := range d.Files {
		names = append(names, f.Name)
	}
	return names
}

// The files of the request, of the thread and of a shortcut are taken.
func TestFiles(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Fix it", "") })
	first := w.discord.Say(dev, with(by(max, "This is how it looks"), w.discord.Upload("1", "shot.png", picture(t))))
	w.discord.Channel(first.ID, acme, "looks", 11, dev)
	w.discord.Say(first.ID, with(by(max, ""), w.discord.Upload("2", "log.txt", []byte("log"))))
	w.discord.Tell(first.ID, with(by(sarah, at+"make a task of this"), w.discord.Upload("3", "mine.png", picture(t))))
	w.sent(1)
	if got := w.stored(); len(got) != 3 || got["shot.png"] != files.Stored || got["log.txt"] != files.Stored || got["mine.png"] != files.Stored {
		t.Errorf("%v", got)
	}
	if n := len(w.brain.Last().Images); n != 2 {
		t.Errorf("saw %d pictures", n)
	}
	chosen := w.discord.Say(dev, with(by(max, "The login fails"), w.discord.Upload("4", "login.png", picture(t))))
	w.discord.Shortcut(dev, sarah, chosen)
	w.sent(2)
	if got := w.taskFiles("ORB-2"); !slices.Equal(got, []string{"login.png"}) {
		t.Errorf("the task of the shortcut has %v", got)
	}
}

// Files come from Discord's file host and from nowhere else, also after a
// redirect.
func TestFilesFromElsewhere(t *testing.T) {
	t.Parallel()
	w := setup(t)
	var calls atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer elsewhere.Close()
	moved, expired, fine := w.discord.Upload("1", "moved.txt", []byte("x")), w.discord.Upload("2", "expired.txt", []byte("x")), w.discord.Upload("3", "fine.txt", []byte("x"))
	w.discord.Redirect("1", elsewhere.URL+"/signed-1")
	w.discord.Expire("2", http.StatusForbidden)
	m := with(by(sarah, at+"look at "+elsewhere.URL+"/text.png"), moved, expired, fine, discord.Attachment{ID: "4", Name: "fake.txt", URL: elsewhere.URL + "/fake"})
	m.ID, m.ChannelID, m.GuildID, m.Mentions = w.discord.Next(), dev, acme, []discord.User{{ID: "100000000000000002"}}
	w.discord.Say(dev, m)
	list := []map[string]any{}
	for _, a := range m.Attachments {
		list = append(list, map[string]any{"id": a.ID, "filename": a.Name, "size": a.Size, "url": a.URL, "proxy_url": elsewhere.URL + "/proxy/" + a.ID})
	}
	w.discord.Event("MESSAGE_CREATE", map[string]any{"id": m.ID, "channel_id": dev, "guild_id": acme, "type": 0, "author": m.Author, "content": m.Content, "mentions": m.Mentions, "attachments": list,
		"embeds": []map[string]any{{"image": map[string]string{"url": elsewhere.URL + "/embed.png"}}}})
	w.sent(1)
	want := map[string]string{"moved.txt": "failed gone", "expired.txt": "failed gone", "fine.txt": files.Stored, "fake.txt": "refused external"}
	got := w.stored()
	for name, state := range want {
		if got[name] != state {
			t.Errorf("%s: %q, want %q", name, got[name], state)
		}
	}
	if calls.Load() != 0 {
		t.Errorf("the other server was asked %d times", calls.Load())
	}
}

// Whoever has no access here stores nothing.
func TestNoAccessNoDownload(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.exec(`UPDATE chat_bindings SET members_only = 1`)
	w.discord.Tell(dev, with(by(sarah, at+"look"), w.discord.Upload("1", "shot.png", picture(t))))
	if p := w.sent(1)[0]; !strings.Contains(p.Content, "cannot use SpaceMate") || w.discord.Fetched("1") != 0 {
		t.Errorf("answered %q, fetched %d times", p.Content, w.discord.Fetched("1"))
	}
}
