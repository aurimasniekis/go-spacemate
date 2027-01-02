package telegrambot_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/aurimasniekis/go-x/telegram/bot"
	"github.com/aurimasniekis/go-x/telegram/bot/bottest"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

func sized(t *testing.T, width, height int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// losing stands before the Bot API and loses the answer to a method once.
type losing struct {
	mu     sync.Mutex
	method string
}

func (l *losing) lose(method string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.method = method
}

func (l *losing) start(t *testing.T) func(*bottest.Server) string {
	return func(s *bottest.Server) string {
		to, err := url.Parse(s.URL())
		if err != nil {
			t.Fatal(err)
		}
		p := httputil.NewSingleHostReverseProxy(to)
		p.ModifyResponse = func(r *http.Response) error {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.method != "" && strings.HasSuffix(r.Request.URL.Path, "/"+l.method) {
				l.method = ""
				panic(http.ErrAbortHandler)
			}
			return nil
		}
		srv := httptest.NewServer(p)
		t.Cleanup(srv.Close)
		return srv.URL
	}
}

func finished(t *testing.T, list ...apptest.Given) (*world, *losing, board.Detail) {
	t.Helper()
	l := &losing{}
	w := setup(t, nil, l.start(t))
	up := spacemantest.New(spacemantest.Space{ID: "spc_01m9d27ymwed59kcc8p0yftccw", Slug: "orbit", Name: "Orbit", State: "active"})
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": up.Serve(t), "read_token": spacemantest.ReadToken, "inbox_token": spacemantest.InboxToken}, nil)
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Fix it", "") })
	w.push(w.message(user(1, "Sarah"), group, "@spacemate_bot make a task of this"))
	w.said(group, 1)
	d := w.Finish(w.admin, up, w.tasks()[0], list...)
	w.said(group, 3) // the answer, and that it was approved and is done
	return w, l, d
}

// shared are the messages that were posted for a release, such as
// "photo photo" for an album; with a caption it starts with "+".
func (w *world) shared() (out []string) {
	for _, c := range w.tg.Calls("sendMessage", "sendPhoto", "sendDocument", "sendMediaGroup") {
		if c.Status != http.StatusOK || c.Params["chat_id"] != strconv.Itoa(group) {
			continue
		}
		plus := ""
		if strings.Contains(c.Params["caption"]+c.Params["media"], "What came of") {
			plus = "+"
		}
		switch c.Method {
		case "sendMessage":
			out = append(out, "text")
		case "sendPhoto":
			out = append(out, plus+"photo")
		case "sendDocument":
			out = append(out, plus+"document")
		default:
			var list []struct{ Type string }
			_ = json.Unmarshal([]byte(c.Params["media"]), &list)
			types := []string{}
			for _, m := range list {
				types = append(types, m.Type)
			}
			out = append(out, plus+strings.Join(types, " "))
		}
	}
	return out[3:] // without those before the release
}

func TestReleaseFiles(t *testing.T) {
	t.Parallel()
	shot, wide := sized(t, 40, 30), sized(t, 420, 20)
	given := map[string]string{"a.png": shot, "b.png": shot, "wide.png": wide, "c.txt": "first", "d.txt": "second"}
	list := []apptest.Given{}
	for name, content := range given {
		list = append(list, apptest.Given{Name: name, Content: content})
	}
	w, _, d := finished(t, list...)
	for i, c := range []struct {
		name, text  string
		files, want []string
	}{
		{"a photo", "See it.", []string{"a.png"}, []string{"+photo"}},
		{"a document", "See it.", []string{"c.txt"}, []string{"+document"}},
		{"a picture that is no photo for Telegram", "See it.", []string{"wide.png"}, []string{"+document"}},
		{"both", "See it.", []string{"a.png", "b.png", "c.txt", "d.txt"}, []string{"+photo photo", "document document"}},
		{"a long text", strings.Repeat("It works. ", 120), []string{"a.png"}, []string{"text", "photo"}},
	} {
		posted, calls, messages := len(w.shared()), len(w.tg.Calls("sendPhoto", "sendDocument")), len(w.tg.Messages(group))
		chosen := []board.Handed{}
		for _, name := range c.files {
			chosen = append(chosen, d.Handed[slices.IndexFunc(d.Handed, func(h board.Handed) bool { return h.Name == name })])
		}
		w.Release(w.admin, 200, d.ID, c.text, i, chosen)
		if _, s := w.Settled(w.admin, d.ID); strings.Count(s, "posted") != 1+len(c.files) {
			t.Errorf("%s: it is %s", c.name, s)
		}
		if got := w.shared()[posted:]; !slices.Equal(got, c.want) {
			t.Errorf("%s: posted %q, not %q", c.name, got, c.want)
		}
		for _, call := range w.tg.Calls("sendPhoto", "sendDocument")[calls:] {
			for _, b := range call.Files {
				if string(b) != given[c.files[0]] {
					t.Errorf("%s: another content was sent", c.name)
				}
			}
		}
		m := w.said(group, messages+1)
		text, entities := m.Caption, m.CaptionEntities
		if c.want[0] == "text" {
			text, entities = m.Text, m.Entities
		}
		if !strings.HasPrefix(text, "Sarah: What came of ORB-1") || !slices.ContainsFunc(entities, func(e bot.MessageEntity) bool { return e.Type == "text_mention" && e.User.ID == 1 }) {
			t.Errorf("%s: it says %q with %+v", c.name, text, entities)
		}
	}
}

func TestReleaseFilesAnswerLost(t *testing.T) {
	t.Parallel()
	w, l, d := finished(t, apptest.Given{Name: "a.txt", Content: "first"}, apptest.Given{Name: "b.txt", Content: "second"})
	l.lose("sendMediaGroup")
	w.Release(w.admin, 200, d.ID, "See it.", 0, d.Handed)
	r, s := w.Settled(w.admin, d.ID)
	if s != "unclear: unclear unclear" || !slices.Equal(w.shared(), []string{"+document document"}) {
		t.Errorf("it is %s, posted %q", s, w.shared())
	}
	w.Decide(w.admin, 200, d.ID, r.ID, "post_again")
	if _, s := w.Settled(w.admin, d.ID); s != "posted: posted posted" || len(w.shared()) != 2 {
		t.Errorf("posted again it is %s, %q", s, w.shared())
	}
}

// A picture that Telegram does not take as a photo goes as a document.
func TestReleaseFilesRefused(t *testing.T) {
	t.Parallel()
	w, _, d := finished(t, apptest.Given{Name: "a.png", Content: sized(t, 40, 30)})
	w.tg.FailNext("sendPhoto", 400, "Bad Request: PHOTO_INVALID_DIMENSIONS", 0)
	w.Release(w.admin, 200, d.ID, "See it.", 0, d.Handed)
	if _, s := w.Settled(w.admin, d.ID); s != "posted: posted" || !slices.Equal(w.shared(), []string{"text", "document"}) {
		t.Errorf("it is %s, posted %q", s, w.shared())
	}
	// The group allows no files at all.
	for _, m := range []string{"sendPhoto", "sendDocument"} {
		w.tg.FailNext(m, 400, "Bad Request: not enough rights to send documents to the chat", 0)
	}
	w.Release(w.admin, 200, d.ID, "See this picture.", 1, d.Handed)
	r, s := w.Settled(w.admin, d.ID)
	if s != "posted: failed" || !strings.Contains(r.Files[0].Reason, "not enough rights") {
		t.Errorf("it is %s, %+v", s, r)
	}
	if got := w.said(group, 7); !strings.HasSuffix(got.Text, ": A file could not be posted here. It is on the task page.") {
		t.Errorf("the group hears %q", got.Text)
	}
	// Too early is no refusal.
	w.tg.FailNext("sendPhoto", 429, "Too Many Requests: retry after 1", 1)
	w.Release(w.admin, 200, d.ID, "Once more.", 2, d.Handed)
	if _, s := w.Settled(w.admin, d.ID); s != "posted: posted" {
		t.Errorf("it is %s", s)
	}
	if got := w.shared(); got[len(got)-1] != "+photo" {
		t.Errorf("posted %q", got)
	}
}

// Telegram counts message IDs in each chat. A message elsewhere with the ID of
// a released file is not that file.
func TestReleasedFileIDsAreOfTheirChat(t *testing.T) {
	t.Parallel()
	w, _, d := finished(t, apptest.Given{Name: "a.txt", Content: strings.Repeat("x", 10)})
	w.Release(w.admin, 200, d.ID, "See it.", 0, d.Handed)
	w.Settled(w.admin, d.ID)
	released, err := strconv.ParseInt(w.Value(`SELECT external_id FROM task_release_files`), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	const other = group - 1
	var foreman spaces.Space
	w.admin.Want(201, "POST", "/api/v1/spaces", space("foreman", "FOR", "spc_01m9d27ymwed59kcc8p0yftccx"), &foreman)
	w.admin.Want(201, "POST", "/api/v1/channels", map[string]any{"platform": "telegram", "installation": "4242", "channel_id": strconv.Itoa(other), "name": "Foreman people", "space_id": foreman.ID,
		"enabled": true, "allow_proposals": true, "allow_foreign": false, "reply_triggers": true, "notify": true, "inquiry_access": "board_only"}, nil)
	w.brain.Think(func(*apptest.Turn) string { return "Fine." })
	m := w.message(user(1, "Sarah"), other, "@spacemate_bot what about this?")
	before := w.message(user(2, "Ann"), other, "the numbers look wrong")
	before.MessageID = released
	m.ReplyToMessage = before
	w.push(m)
	w.said(other, 1)
	if p := w.brain.Last().Prompt; !strings.Contains(p, "the numbers look wrong") {
		t.Errorf("the message replied to is gone: %s", p)
	}
}
