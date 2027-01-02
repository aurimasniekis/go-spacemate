package chat_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/files"
)

// sharer is a platform that takes files. It writes down what it is asked to
// post, such as "text+a.txt b.txt", and posts it unless answer says otherwise.
type sharer struct {
	mu     sync.Mutex
	asked  []string
	got    map[string]string // the contents
	answer func(ctx context.Context, what string, list []chat.Upload) error
	with   bool // a text goes with files
	most   int  // files in a message
	takes  func(files.File) string
}

func (p *sharer) Working(context.Context, chat.Incoming) {}

func (p *sharer) do(ctx context.Context, what string, list []chat.Upload) error {
	p.mu.Lock()
	p.asked = append(p.asked, what)
	answer := p.answer
	p.mu.Unlock()
	if answer != nil {
		if err := answer(ctx, what, list); err != nil {
			return err
		}
	}
	for _, f := range list {
		if f.Content != nil {
			b, err := io.ReadAll(f.Content)
			if err != nil {
				return err
			}
			p.mu.Lock()
			p.got[f.Name] = string(b)
			p.mu.Unlock()
		}
	}
	return nil
}

// done is do with the ID of a message, which only a posted one has.
func (p *sharer) done(ctx context.Context, what string, list []chat.Upload) (string, error) {
	if err := p.do(ctx, what, list); err != nil {
		return "", err
	}
	return "3", nil
}

func (p *sharer) Send(ctx context.Context, _ chat.Destination, text string) (string, error) {
	switch {
	case strings.Contains(text, "could not be posted here"):
		return p.done(ctx, "line: "+text, nil)
	case !strings.Contains(text, "What came of"):
		return "1", nil // the answer to the request
	}
	return p.done(ctx, "text", nil)
}

func (p *sharer) Takes(f files.File) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.takes != nil {
		return p.takes(f)
	}
	return ""
}

func (p *sharer) Fit(_ chat.Destination, _ string, list []files.File) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return min(len(list), p.most), p.with
}

// apart makes the text and every file a message of its own.
func (p *sharer) apart(apart bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.with, p.most = true, 10; apart {
		p.with, p.most = false, 1
	}
}

func (p *sharer) Share(ctx context.Context, _ chat.Destination, text string, list []chat.Upload) (string, error) {
	names := []string{}
	for _, f := range list {
		names = append(names, f.Name)
	}
	what := strings.Join(names, " ")
	if text != "" {
		what = "text+" + what
	}
	return p.done(ctx, what, list)
}

func (p *sharer) say(answer func(ctx context.Context, what string, list []chat.Upload) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answer = answer
}

func (p *sharer) list() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.asked)
}

// uploader takes the content first, as Slack does.
type uploader struct{ *sharer }

func (p uploader) Upload(ctx context.Context, f chat.Upload) (string, error) {
	return "up-" + f.Name, p.do(ctx, "upload "+f.Name, []chat.Upload{f})
}

func (p uploader) Share(ctx context.Context, to chat.Destination, text string, list []chat.Upload) (string, error) {
	for _, f := range list {
		if f.Uploaded != "up-"+f.Name || f.Content != nil {
			return "", chat.PermanentError{Err: fmt.Errorf("%s is not uploaded", f.Name)}
		}
	}
	return p.sharer.Share(ctx, to, text, list)
}

func newSharer() *sharer { return &sharer{got: map[string]string{}, with: true, most: 10} }

var twoFiles = []apptest.Given{{Name: "a.txt", Content: "first"}, {Name: "b.txt", Content: "second"}} //nolint:gochecknoglobals // read-only

// given is a finished task with two files from a chat on p.
func (w *world) given(p chat.Platform) (board.Task, []board.Handed) {
	w.t.Helper()
	task := w.asked(p, nil)
	return task, w.HandOver(w.admin, w.up, task.ID, twoFiles...).Handed
}

func (w *world) manager(username string) {
	w.t.Helper()
	w.exec(`UPDATE space_members SET role = 'manager' WHERE user_id = (SELECT id FROM users WHERE username = '` + username + `')`)
}

func (w *world) settled(task board.Task) (board.Release, string) {
	w.t.Helper()
	return w.Settled(w.admin, task.ID)
}

func (w *world) resolve(status int, task board.Task, r board.Release, action string) {
	w.t.Helper()
	w.admin.Want(status, "POST", "/api/v1/tasks/"+task.ID+"/releases/"+r.ID, map[string]string{"action": action, "place": w.place(task).ID}, nil)
}

func equal(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: posted %q, not %q", what, got, want)
	}
}

// Whoever sees the task sees a released file, and nobody a file that was not
// released. Released twice, it is posted once.
func TestReleaseWithFiles(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := newSharer()
	w.Work()
	task, list := w.given(p)
	for _, h := range list {
		if status, _ := body(t, w.sarah, "GET", "/tasks/"+task.ID+"/files/"+h.File.ID, nil); status != 404 {
			t.Errorf("before: %d", status)
		}
	}
	var preview board.ReleasePreview
	w.admin.Want(200, "GET", "/api/v1/tasks/"+task.ID+"/releases", nil, &preview)
	if len(preview.Files) != 2 || preview.Files[0].Reason != "" || preview.Where == "" {
		t.Errorf("the preview is %+v", preview)
	}
	in := map[string]any{"text": "See the file.", "after": 0, "place": preview.ID, "files": apptest.Chosen(list[:1])}
	token := w.WithToken(w.admin.Token("*:*"))
	for who, c := range map[string]*apptest.Client{"requester": w.sarah, "an administrator's token": token} {
		if status, _ := body(t, c, "POST", "/tasks/"+task.ID+"/releases", in); status != 403 {
			t.Errorf("%s releases: %d", who, status)
		}
	}
	var wg sync.WaitGroup
	results := make([]int, 5)
	for i := range results {
		wg.Go(func() {
			res := w.admin.Do(t.Context(), "POST", "/api/v1/tasks/"+task.ID+"/releases", in, nil)
			_ = res.Body.Close()
			results[i] = res.StatusCode
		})
	}
	wg.Wait()
	slices.Sort(results)
	if !slices.Equal(results, []int{200, 409, 409, 409, 409}) {
		t.Errorf("answered %v", results)
	}
	if _, s := w.settled(task); s != "posted: posted" {
		t.Errorf("it is %s", s)
	}
	equal(t, "two clicks", p.list(), "text+a.txt")
	if p.got["a.txt"] != "first" {
		t.Errorf("sent %q", p.got)
	}
	for who, c := range map[string]*apptest.Client{"requester": w.sarah, "token": token} {
		r := w.detail(c, task.ID).Releases[0]
		if len(r.Files) != 1 || r.Files[0].File.Name != "a.txt" || r.Files[0].State != "" {
			t.Errorf("%s sees %+v", who, r.Files)
		}
		if status, got := body(t, c, "GET", "/tasks/"+task.ID+"/files/"+list[0].File.ID, nil); status != 200 || got != "first" {
			t.Errorf("%s gets %d %q", who, status, got)
		}
		if status, _ := body(t, c, "GET", "/tasks/"+task.ID+"/files/"+list[1].File.ID, nil); status != 404 {
			t.Errorf("%s gets what was not released: %d", who, status)
		}
	}
	if _, log := body(t, w.admin, "GET", "/audit-events?target_id="+task.ID, nil); strings.Contains(log, "a.txt") || !strings.Contains(log, list[0].File.ID) {
		t.Error("the audit log has the name of the file, or not its ID")
	}
	// Taken back later, it stays: it cannot be taken out of the thread either.
	w.exec(`UPDATE task_handovers SET gone_at = 1`)
	if _, err := w.Board.FetchNext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status, _ := body(t, w.sarah, "GET", "/tasks/"+task.ID+"/files/"+list[0].File.ID, nil); status != 200 {
		t.Errorf("after it was taken back: %d", status)
	}
}

// In the web chat the files are in the conversation at once.
func TestReleaseWithFilesOnTheWeb(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.Work()
	w.brain.Think(func(b *apptest.Turn) string { return b.Propose("Repair the export", "") })
	th := w.answered(w.sarah, w.start(w.sarah, "please repair it").ID, 1)
	var task board.Task
	w.admin.Want(200, "GET", "/api/v1/tasks/"+th.Tasks[0], nil, &task)
	list := w.Finish(w.admin, w.up, task, twoFiles...).Handed
	w.Release(w.admin, 200, task.ID, "It works.", 0, list)
	if _, s := w.settled(task); s != "posted: posted posted" {
		t.Errorf("it is %s", s)
	}
	w.sarah.Want(200, "GET", "/api/v1/conversations/"+th.ID, nil, &th)
	last := th.Messages[len(th.Messages)-1]
	if len(last.Files) != 2 || last.Files[1].Name != "b.txt" {
		t.Fatalf("the conversation has %+v", last)
	}
	if status, got := body(t, w.sarah, "GET", "/conversations/"+th.ID+"/files/"+last.Files[1].ID, nil); status != 200 || got != "second" {
		t.Errorf("she gets %d %q", status, got)
	}
}

// The server dies, or is stopped, in every step. Nothing is posted twice, and
// what may be there is for a reviewer to say.
func TestStopsWhileSharing(t *testing.T) {
	t.Parallel()
	type stop struct {
		at, states string
		apart      bool
		after      []string // what is asked after the restart
		sent       []string // and after the reviewer says it is not there
	}
	for kind, list := range map[string][]stop{
		"at once": {
			{"text+a.txt b.txt", "unclear: unclear unclear", false, nil, []string{"text+a.txt b.txt"}},
			{"text", "unclear: failed failed", true, nil, []string{"text", "a.txt", "b.txt"}},
			{"a.txt", "posted: unclear posted", true, []string{"b.txt"}, []string{"a.txt"}},
			{"b.txt", "posted: posted unclear", true, nil, []string{"b.txt"}},
		},
		"upload": {
			{"text", "unclear: failed failed", false, nil, []string{"text", "upload a.txt", "upload b.txt", "a.txt b.txt"}},
			{"upload a.txt", "posted: posted posted", false, []string{"upload a.txt", "upload b.txt", "a.txt b.txt"}, nil},
			{"upload b.txt", "posted: posted posted", false, []string{"upload b.txt", "a.txt b.txt"}, nil},
			{"a.txt b.txt", "posted: unclear unclear", false, nil, []string{"upload a.txt", "upload b.txt", "a.txt b.txt"}},
		},
	} {
		for _, dies := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, dies %v", kind, dies), func(t *testing.T) {
				t.Parallel()
				w := setup(t)
				p := newSharer()
				var on chat.Platform = p
				if kind == "upload" {
					p.with, on = false, uploader{p}
				}
				stop := sync.OnceFunc(w.StartJobs(context.Background()))
				t.Cleanup(func() { stop() })
				task, files := w.given(on)
				for i, c := range list {
					if kind != "upload" {
						p.apart(c.apart)
					}
					reached, over := make(chan struct{}), make(chan struct{})
					var once sync.Once
					p.say(func(ctx context.Context, what string, list []chat.Upload) error {
						if what != c.at {
							return nil
						}
						// All of it arrived, and the answer never comes.
						for _, f := range list {
							if f.Content != nil {
								_, _ = io.Copy(io.Discard, f.Content)
							}
						}
						once.Do(func() { close(reached) })
						if dies {
							<-over
							return errors.New("the server is dead")
						}
						<-ctx.Done()
						return ctx.Err()
					})
					w.Release(w.admin, 200, task.ID, "See the files.", i, files)
					select {
					case <-reached:
					case <-time.After(20 * time.Second):
						close(over)
						t.Fatalf("it never came to %s: %q", c.at, p.list())
					}
					before := len(p.list())
					if dies {
						w.Restart()
						close(over)
						stop()
					} else {
						stop()
						w.Restart()
					}
					p.say(nil)
					w.Chat.Register(chat.Slack, on)
					stop = sync.OnceFunc(w.StartJobs(context.Background()))
					r, s := w.settled(task)
					if s != c.states {
						t.Errorf("%s: after the restart it is %s, not %s", c.at, s, c.states)
					}
					after := p.list()[before:]
					equal(t, c.at+": after the restart", after, c.after...)
					if c.sent != nil {
						// A reviewer looked: it is not there.
						w.resolve(200, task, r, "post_again")
						if _, s := w.settled(task); s != "posted: posted posted" {
							t.Errorf("%s: posted again it is %s", c.at, s)
						}
						equal(t, c.at+": posted again", p.list()[before+len(after):], c.sent...)
					}
					w.resolve(409, task, r, "post_again")
				}
			})
		}
	}
}

// Every answer a platform can give to a step.
func TestAnswersToSharing(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := newSharer()
	w.Work()
	w.manager("sarah")
	task, list := w.given(p)
	no := chat.PermanentError{Err: errors.New("No such files here.")}
	for i, c := range []struct {
		name, text  string
		apart       bool
		answer      func(n int, what string, list []chat.Upload) error
		states, why string
		asked       []string
	}{
		{name: "the files are refused", text: "See the attached files.", states: "posted: failed failed", why: "No such files here.",
			answer: func(_ int, what string, _ []chat.Upload) error {
				if strings.Contains(what, ".txt") {
					return no
				}
				return nil
			},
			asked: []string{"text+a.txt b.txt", "text", "a.txt", "b.txt", "line: 2 files could not be posted here. They are on the task page."}},
		{name: "one file is refused, and the text does not speak of files", text: "Veikia.", states: "posted: posted failed", why: "No such files here.",
			answer: func(_ int, what string, _ []chat.Upload) error {
				if strings.Contains(what, "b.txt") {
					return no
				}
				return nil
			},
			asked: []string{"text+a.txt b.txt", "text", "a.txt", "b.txt", "line: A file could not be posted here. It is on the task page."}},
		{name: "everything is refused", text: "See the file.", states: "failed: failed failed", why: "No such files here.",
			answer: func(int, string, []chat.Upload) error { return no }, asked: []string{"text+a.txt b.txt", "text"}},
		{name: "the answer is lost", text: "See the file.", states: "unclear: unclear unclear", why: "connection reset",
			answer: func(_ int, _ string, list []chat.Upload) error {
				for _, f := range list {
					_, _ = io.Copy(io.Discard, f.Content)
				}
				return errors.New("connection reset")
			}, asked: []string{"text+a.txt b.txt"}},
		{name: "the connection breaks before all was sent", text: "See the file.", states: "posted: posted posted",
			answer: func(n int, _ string, list []chat.Upload) error {
				if n > 0 {
					return nil
				}
				_, _ = list[0].Content.Read(make([]byte, 2))
				return errors.New("connection reset")
			}, asked: []string{"text+a.txt b.txt", "text+a.txt b.txt"}},
		{name: "it is too early", text: "See the file.", states: "posted: posted posted",
			answer: func(n int, _ string, _ []chat.Upload) error {
				if n > 0 {
					return nil
				}
				return chat.RetryError{Err: errors.New("slow down")}
			}, asked: []string{"text+a.txt b.txt", "text+a.txt b.txt"}},
		{name: "the answer to one file is lost", text: "See the file.", apart: true, states: "posted: unclear posted", why: "connection reset",
			answer: func(_ int, what string, list []chat.Upload) error {
				if what != "a.txt" {
					return nil
				}
				_, _ = io.Copy(io.Discard, list[0].Content)
				return errors.New("connection reset")
			}, asked: []string{"text", "a.txt", "b.txt"}},
	} {
		t.Run(c.name, func(t *testing.T) { //nolint:paralleltest // one after the other on one task
			p.apart(c.apart)
			n, before := -1, len(p.list())
			const told = `SELECT count(*) FROM notifications WHERE kind LIKE 'release!_%' ESCAPE '!'`
			heard := w.Value(told)
			p.say(func(_ context.Context, what string, list []chat.Upload) error {
				n++
				return c.answer(n, what, list)
			})
			w.Release(w.admin, 200, task.ID, c.text, i, list)
			r, s := w.settled(task)
			if s != c.states {
				t.Errorf("it is %s, not %s", s, c.states)
			}
			equal(t, c.name, p.list()[before:], c.asked...)
			for _, f := range r.Files {
				if f.State != "posted" && !strings.Contains(f.Reason, c.why) && !strings.Contains(f.Reason, "nobody knows") {
					t.Errorf("the reason is %q", f.Reason)
				}
			}
			if (w.Value(told) == heard) != (s == "posted: posted posted") {
				t.Errorf("%s, and the managers heard %s, before %s", s, w.Value(told), heard)
			}
			before = len(p.list())
			// What is there stays, and only the rest is posted again.
			if s == "posted: posted failed" {
				// Refused once more: the thread has heard it.
				w.resolve(200, task, r, "post_again")
				w.settled(task)
				equal(t, "refused again", p.list()[before:], "b.txt", "b.txt")
				before = len(p.list())
				p.say(nil)
				w.resolve(200, task, r, "post_again")
				if _, s := w.settled(task); s != "posted: posted posted" {
					t.Errorf("posted again it is %s", s)
				}
				equal(t, "posted again", p.list()[before:], "b.txt")
			}
			if strings.Contains(s, "unclear") {
				w.resolve(200, task, r, "posted")
				if _, s := w.settled(task); s != "posted: posted posted" || len(p.list()) != before {
					t.Errorf("it is there: %s, %q", s, p.list()[before:])
				}
			}
		})
	}
}

// A platform, or an app, that may not send files still gets the text.
func TestFilesThatCannotGoThere(t *testing.T) {
	t.Parallel()
	w := setup(t)
	old := &teller{}
	w.Work()
	task, list := w.given(old)
	var preview board.ReleasePreview
	w.admin.Want(200, "GET", "/api/v1/tasks/"+task.ID+"/releases", nil, &preview)
	if len(preview.Files) != 2 || preview.Files[0].Reason != "SpaceMate cannot send files to Slack." {
		t.Errorf("the preview is %+v", preview)
	}
	in := map[string]any{"text": "It works.", "after": 0, "place": preview.ID, "files": apptest.Chosen(list)}
	status, b := body(t, w.admin, "POST", "/tasks/"+task.ID+"/releases", in)
	if status != 409 || !strings.Contains(b, "a.txt") || !strings.Contains(b, "body.files[1]") || !strings.Contains(b, board.FileNotAllowed) {
		t.Errorf("%d %s", status, b)
	}
	w.Release(w.admin, 200, task.ID, "It works.", 0, nil)
	w.settled(task)
	if old.count() != 1 {
		t.Errorf("posted %d times", old.count())
	}
}

// The platform forbids files only after the release.
func TestFilesThatCannotGoThereAnyMore(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := newSharer()
	stop := sync.OnceFunc(w.StartJobs(context.Background()))
	t.Cleanup(func() { stop() })
	task, list := w.given(p)
	p.say(func(context.Context, string, []chat.Upload) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.takes = func(files.File) string { return "No permission." }
		return chat.RetryError{Err: errors.New("busy")}
	})
	w.Release(w.admin, 200, task.ID, "See the file.", 0, list[:1])
	apptest.Eventually(t, "the first try", func() bool { return len(p.list()) > 0 })
	p.say(nil)
	r, s := w.settled(task)
	if s != "posted: failed" || r.Files[0].Reason != "No permission." {
		t.Errorf("it is %s, %+v", s, r)
	}
	equal(t, "without permission", p.list(), "text+a.txt", "text", "line: A file could not be posted here. It is on the task page.")

	// The permission is back for a moment, and gone again when it is tried: the
	// thread does not hear it twice, also after a restart.
	stop()
	w.Restart()
	p.mu.Lock()
	p.takes = nil
	p.mu.Unlock()
	w.Chat.Register(chat.Slack, p)
	stop = sync.OnceFunc(w.StartJobs(context.Background()))
	p.say(func(context.Context, string, []chat.Upload) error {
		return chat.PermanentError{Err: errors.New("No such files here.")}
	})
	before := len(p.list())
	w.resolve(200, task, r, "post_again")
	if _, s := w.settled(task); s != "posted: failed" {
		t.Errorf("tried again it is %s", s)
	}
	equal(t, "tried again", p.list()[before:], "a.txt", "a.txt")
}

// SpaceMan is asked before a file is released, and only then.
func TestSpaceManIsAskedFirst(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := newSharer()
	w.Work()
	task, list := w.given(p)
	place := w.place(task).ID
	refused := func(name, says, reason string, files ...board.ChosenFile) {
		t.Helper()
		status, b := body(t, w.admin, "POST", "/tasks/"+task.ID+"/releases", map[string]any{"text": "It works.", "after": 0, "place": place, "files": files})
		if status != 409 && status != 503 && status != 422 || !strings.Contains(b, says) || !strings.Contains(b, reason) {
			t.Errorf("%s: %d %s", name, status, b)
		}
	}
	both := apptest.Chosen(list)
	w.up.Alter(func(map[string]any) any { return nil })
	refused("SpaceMan fails", "b.txt", board.FileUnchecked, both...)
	w.up.Alter(func(item map[string]any) any { delete(item, "linked_id"); return item })
	refused("the task is not linked", "a.txt", board.FileUnchecked, both...)
	refused("the task is not linked", "no longer links this item to a task", "released without files", both...)
	w.up.Alter(func(item map[string]any) any { item["requester_files"] = "what?"; return item })
	refused("the list cannot be read", "a.txt", board.FileUnchecked, both...)
	w.up.Alter(nil)
	refused("another content", "a.txt", "body.files[0]", board.ChosenFile{ID: both[0].ID, SHA256: strings.Repeat("0", 64)})
	refused("a file of nobody", "not handed over", "body.files[0]", board.ChosenFile{ID: "fil_none", SHA256: both[0].SHA256})
	refused("twice", "twice", "body.files[1]", both[0], both[0])
	if len(w.detail(w.admin, task.ID).Handed) != 2 {
		t.Error("an answer that says nothing hid a file")
	}
	// Taken back a moment ago.
	w.up.TakeBack(w.Value(`SELECT attachment_id FROM task_handovers WHERE name = 'b.txt'`))
	refused("taken back", "“b.txt”", "body.files[1]", both...)
	if h := w.detail(w.admin, task.ID).Handed; len(h) != 1 {
		t.Errorf("the task still shows %+v", h)
	}
	if n := len(w.detail(w.admin, task.ID).Releases); n != 0 || len(p.list()) != 0 {
		t.Errorf("%d releases, posted %q", n, p.list())
	}
	// A text alone needs no SpaceMan.
	w.up.Alter(func(map[string]any) any { return nil })
	w.Release(w.admin, 200, task.ID, "It works.", 0, nil)
	w.settled(task)
	equal(t, "the text alone", p.list(), "text")
}

// A file that is taken back while the release waits is not sent, and nobody but
// reviewers hears of it.
func TestTakenBackBeforeItWasSent(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := newSharer()
	w.Work()
	task, list := w.given(p)
	p.say(func(context.Context, string, []chat.Upload) error { return chat.RetryError{Err: errors.New("busy")} })
	w.Release(w.admin, 200, task.ID, "See the file.", 0, list)
	apptest.Eventually(t, "the first try", func() bool { return len(p.list()) > 0 })
	w.exec(`UPDATE task_handovers SET gone_at = 1 WHERE name = 'b.txt'`)
	p.say(nil)
	r, s := w.settled(task)
	if s != "posted: posted withheld" || !strings.Contains(r.Files[1].Reason, "taken back") {
		t.Errorf("it is %s, %+v", s, r)
	}
	// Nothing in the thread says that a file was taken back.
	if got := p.list(); got[len(got)-1] != "text+a.txt" {
		t.Errorf("posted %q", got)
	}
	d := w.detail(w.sarah, task.ID)
	if slices.ContainsFunc(d.History, func(e board.Entry) bool { return strings.Contains(e.Body, "every file") }) {
		t.Errorf("the history tells of it: %+v", d.History)
	}
	if len(d.Releases[0].Files) != 1 {
		t.Errorf("the requester sees %+v", d.Releases[0].Files)
	}
	if status, _ := body(t, w.sarah, "GET", "/tasks/"+task.ID+"/files/"+list[1].File.ID, nil); status != 404 {
		t.Errorf("the requester gets it: %d", status)
	}
}

// The rules of the thread hold for every file, also for one that waits after
// the text was posted.
func TestPlaceIsLostBetweenFiles(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := newSharer()
	p.apart(true)
	w.Work()
	task, list := w.given(p)
	conversation := w.Value(`SELECT conversation_id FROM tasks`)
	for i, c := range []struct{ name, change, back string }{
		{"another space", `UPDATE chat_bindings SET space_id = (SELECT id FROM spaces WHERE slug = 'foreman')`, `UPDATE chat_bindings SET space_id = (SELECT id FROM spaces WHERE slug = 'orbit')`},
		{"channel off", `UPDATE chat_bindings SET enabled = 0`, `UPDATE chat_bindings SET enabled = 1`},
		{"no notifications", `UPDATE chat_bindings SET notify = 0`, `UPDATE chat_bindings SET notify = 1`},
		{"somewhere else", `UPDATE invocations SET request = json_set(request, '$.to.thread_id', '9.9')`, `UPDATE invocations SET request = json_set(request, '$.to.thread_id', '1.1')`},
		{"the task is moved", `UPDATE tasks SET conversation_id = NULL`, `UPDATE tasks SET conversation_id = '` + conversation + `'`},
	} {
		before := len(p.list())
		p.say(func(_ context.Context, what string, _ []chat.Upload) error {
			if what == "a.txt" {
				w.exec(c.change)
			}
			return nil
		})
		w.Release(w.admin, 200, task.ID, "See the file.", i, list)
		r, s := w.settled(task)
		if s != "posted: posted not_posted" || r.Files[1].Reason == "" {
			t.Errorf("%s: it is %s, %+v", c.name, s, r)
		}
		equal(t, c.name, p.list()[before:], "text", "a.txt")
		w.exec(c.back)
	}
	// The conversation is deleted while a file is being sent.
	goOn := make(chan struct{})
	p.say(func(_ context.Context, what string, _ []chat.Upload) error {
		if what == "a.txt" {
			w.exec(`DELETE FROM conversations`)
			<-goOn
		}
		return nil
	})
	w.Release(w.admin, 200, task.ID, "See the file.", 5, list)
	apptest.Eventually(t, "the deletion", func() bool { return w.Value(`SELECT count(*) FROM conversations`) == "0" })
	if r, s := w.settled(task); s != "posted: unclear failed" || r.Files[0].Reason == "" {
		t.Errorf("while it is sent it is %s, %+v", s, r)
	}
	close(goOn)
	apptest.Eventually(t, "the answer", func() bool {
		r, s := w.settled(task)
		return s == "posted: posted failed" && !r.CanPost && r.Files[1].Reason != ""
	})
}

// A stuck upload holds up neither messages nor other releases, and while a
// release waits its files stay.
func TestStuckUpload(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := newSharer()
	w.Work()
	task, list := w.given(p)
	stuck := make(chan struct{})
	release := sync.OnceFunc(func() { close(stuck) })
	t.Cleanup(release)
	p.say(func(ctx context.Context, what string, _ []chat.Upload) error {
		if what == "text+a.txt" {
			select {
			case <-stuck:
			case <-ctx.Done():
			}
		}
		return nil
	})
	w.Release(w.admin, 200, task.ID, "See the file.", 0, list[:1])
	apptest.Eventually(t, "the upload", func() bool { return len(p.list()) == 1 })
	w.Release(w.admin, 200, task.ID, "And this.", 1, nil)
	w.Release(w.admin, 200, task.ID, "And the other file.", 2, list[1:])
	apptest.Eventually(t, "the others", func() bool {
		d := w.detail(w.admin, task.ID).Releases
		return d[1].State == "posted" && d[2].State == "posted" && d[2].Files[0].State == "posted"
	})
	// Old enough to go, closed long ago, and taken back.
	w.exec(`UPDATE tasks SET closed_at = 1, state = 'done'`)
	w.exec(`UPDATE files SET created_at = 1`)
	w.exec(`UPDATE task_releases SET created_at = 1`)
	w.exec(`DELETE FROM task_handovers`)
	if err := w.Files.Retain(t.Context(), 30); err != nil {
		t.Fatal(err)
	}
	w.admin.Want(200, "POST", "/api/v1/storage/files/cleanup", map[string]any{"older_than_days": 1, "dry_run": false}, nil)
	if got := w.Value(`SELECT group_concat(name || ' ' || state, ', ') FROM (SELECT * FROM files ORDER BY name)`); got != "a.txt stored, b.txt removed" {
		t.Errorf("while it waits: %s", got)
	}
	release()
	w.settled(task)
	if err := w.Files.Retain(t.Context(), 30); err != nil {
		t.Fatal(err)
	}
	if got := w.Value(`SELECT count(*) FROM files WHERE state = 'stored'`); got != "0" {
		t.Errorf("%s files stay for ever", got)
	}
	if status, _ := body(t, w.sarah, "GET", "/tasks/"+task.ID+"/files/"+list[0].File.ID, nil); status != http.StatusNotFound {
		t.Errorf("its content: %d", status)
	}
}

// What certainly was not posted is tried again, but not for ever.
func TestSharingIsGivenUp(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := newSharer()
	w.Work()
	task, list := w.given(p)
	for i, c := range []struct {
		name, change, states string
		answer               error
		asked                []string
	}{
		{"after a day", `UPDATE outgoing_messages SET created_at = 1`, "failed: failed failed", chat.RetryError{Err: errors.New("busy")}, []string{"text+a.txt b.txt", "text+a.txt b.txt"}},
		{"after the content broke off eight times", `UPDATE task_release_files SET attempts = 7`, "posted: posted posted", errors.New("connection reset"), []string{"text+a.txt b.txt", "text+a.txt b.txt", "text", "a.txt", "b.txt"}},
	} {
		before := len(p.list())
		p.say(func(_ context.Context, what string, list []chat.Upload) error {
			if what != "text+a.txt b.txt" {
				return nil
			}
			_, _ = list[0].Content.Read(make([]byte, 1))
			return c.answer
		})
		w.Release(w.admin, 200, task.ID, "See the file.", i, list)
		apptest.Eventually(t, "the first try", func() bool {
			return w.Value(`SELECT count(*) FROM outgoing_messages WHERE state = 'pending' AND attempts = 1`) == "1"
		})
		w.exec(c.change)
		if r, s := w.settled(task); s != c.states {
			t.Errorf("%s: it is %s, %+v", c.name, s, r)
		}
		equal(t, c.name, p.list()[before:], c.asked...)
	}
}
