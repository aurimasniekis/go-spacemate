package board_test

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

// working is a world with one delivered task that SpaceMan works on.
func working(t *testing.T) (*world, string) {
	w := approved(t)
	w.step()
	correlation := w.up.Items()[0].CorrelationID
	w.up.Triage(correlation, "in_progress", "", "running")
	return w, correlation
}

func (w *world) follow() {
	w.t.Helper()
	// Also a finished task is looked at again at once.
	w.exec(`UPDATE deliveries SET checked_at = 0`)
	if err := w.Board.Follow(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
}

// fetch takes in all that is due, and returns how many tries that were.
func (w *world) fetch() (n int) {
	w.t.Helper()
	for {
		worked, err := w.Board.FetchNext(w.t.Context())
		if err != nil {
			w.t.Fatal(err)
		}
		if !worked {
			return n
		}
		n++
	}
}

func (w *world) retry() int {
	w.t.Helper()
	w.exec(`UPDATE task_handovers SET next_attempt_at = 0`)
	return w.fetch()
}

func (w *world) handed() map[string]board.Handed {
	w.t.Helper()
	out := map[string]board.Handed{}
	for _, h := range w.get(w.admin, "ORB-1").Handed {
		out[h.Name] = h
	}
	return out
}

func (w *world) content(c *apptest.Client, h board.Handed) (int, string) {
	w.t.Helper()
	return text(w.t, c, "/tasks/ORB-1/files/"+h.File.ID)
}

func TestHandedOverFiles(t *testing.T) {
	w, correlation := working(t)
	w.up.Hand(correlation, "../shot.bin", "\x00the screen", "What it\nlooks <b>like</b>\xe2\x80\xae")
	w.follow()
	if h := w.handed()["shot.bin"]; h.State != "waiting" || h.File != nil {
		t.Fatalf("before it is fetched: %+v", h)
	}
	if n := w.fetch(); n != 1 {
		t.Fatalf("%d tries", n)
	}
	h := w.handed()["shot.bin"]
	if h.State != "stored" || h.Caption != "What it looks <b>like</b>" || h.File == nil {
		t.Fatalf("%+v", h)
	}
	if status, body := w.content(w.admin, h); status != 200 || body != "\x00the screen" {
		t.Errorf("%d %q", status, body)
	}
	// Once, also when it is listed again and after a restart.
	w.follow()
	w.Restart()
	w.admin = w.Admin()
	w.follow()
	if n := w.retry(); n != 0 || w.up.Downloads() != 1 {
		t.Errorf("fetched again: %d tries, %d downloads", n, w.up.Downloads())
	}
	// A task that is done can still get one, and have one taken back.
	w.up.Triage(correlation, "done", "", "done")
	w.follow()
	late := w.up.Hand(correlation, "late.txt", "late", "")
	w.follow()
	w.fetch()
	kept := w.handed()["late.txt"]
	if kept.State != "stored" {
		t.Fatalf("after the task was done: %+v", kept)
	}
	w.up.TakeBack(late)
	w.follow()
	if _, ok := w.handed()["late.txt"]; ok {
		t.Error("what was taken back is still listed")
	}
	if status, _ := w.content(w.admin, kept); status != http.StatusNotFound || w.gone(kept.File.ID) {
		t.Errorf("what was taken back: %d, content gone %v", status, w.gone(kept.File.ID))
	}
	// The content goes after a week.
	w.fetch()
	if w.gone(kept.File.ID) {
		t.Error("gone at once")
	}
	w.exec(`UPDATE task_handovers SET gone_at = 1 WHERE gone_at IS NOT NULL`)
	w.fetch()
	if !w.gone(kept.File.ID) {
		t.Error("the content stays for ever")
	}
	if status, _ := w.content(w.admin, h); status != 200 {
		t.Errorf("the other file went too: %d", status)
	}
}

var checked = regexp.MustCompile(`"checked_at":"[^"]*"`) //nolint:gochecknoglobals // read-only

func TestOnlyReviewersSeeHandedOverFiles(t *testing.T) {
	w := setup(t)
	sarah, max := w.user("sarah", "viewer", w.orbit, "contributor"), w.user("max", "editor", w.orbit, "manager")
	vera := w.user("vera", "viewer", w.orbit, "viewer")
	task := w.propose(sarah, "Something")
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
	w.step()
	correlation := w.up.Items()[0].CorrelationID
	w.up.Triage(correlation, "in_progress", "", "running")
	w.follow()
	token := w.WithToken(w.admin.Token("tasks:read", "spaces:read", "assistant:use"))
	body := func(c *apptest.Client, path string) string {
		res := c.Do(t.Context(), "GET", "/api/v1"+path, nil, nil)
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(path, res.StatusCode, err)
		}
		// When SpaceMan was last asked moves with every look.
		return res.Header.Get("ETag") + checked.ReplaceAllString(string(b), "")
	}
	paths := []string{"/tasks/ORB-1", "/tasks", "/tasks/ORB-1/comments", "/activity"}
	others := map[string]*apptest.Client{"requester": sarah, "viewer": vera, "token": token}
	before := map[string]string{}
	for who, c := range others {
		for _, p := range paths {
			before[who+p] = body(c, p)
		}
	}
	audited := w.Value(`SELECT count(*) FROM audit_events`)
	events := w.Value(`SELECT count(*) FROM event_outbox`)

	w.up.Hand(correlation, "secretname.bin", "secretcontent", "secretcaption")
	w.follow()
	w.fetch()
	h := w.handed()["secretname.bin"]
	if h.File == nil {
		t.Fatalf("%+v", h)
	}
	if got := w.get(max, "ORB-1").Handed; len(got) != 1 || got[0].Caption != "secretcaption" {
		t.Errorf("a reviewer sees %+v", got)
	}
	if status, got := w.content(max, h); status != 200 || got != "secretcontent" {
		t.Errorf("a reviewer gets %d %q", status, got)
	}
	attachment := w.Value(`SELECT attachment_id FROM task_handovers`)
	// Nothing changes for anybody else, not even a count or a version.
	for who, c := range others {
		for _, p := range paths {
			if got := body(c, p); got != before[who+p] {
				t.Errorf("%s sees a change of %s: %s", who, p, got)
			}
		}
		got, content := w.content(c, h)
		none, _ := text(t, c, "/tasks/ORB-1/files/fil_none")
		if got != none || got == 200 || strings.Contains(content, "secret") {
			t.Errorf("%s: %d %q", who, got, content)
		}
	}
	if w.Value(`SELECT count(*) FROM audit_events`) != audited || w.Value(`SELECT count(*) FROM event_outbox`) != events {
		t.Error("the audit log or the events say something of the file")
	}
	for _, said := range []string{"secretname", "secretcaption", "secretcontent", attachment} {
		if strings.Contains(w.Logs(), said) {
			t.Errorf("the log says %q", said)
		}
	}
}

func TestHandedOverFilesThatAreNotTaken(t *testing.T) {
	w, correlation := working(t)
	limits := func(file int) {
		w.admin.Put(200, "/api/v1/settings/files", map[string]any{"file_mb": file, "total_mb": 100, "message_files": 10, "task_files": 20, "person_daily_mb": 100}, nil)
	}
	limits(1)
	w.up.Hand(correlation, "large.bin", strings.Repeat("x", 1<<20+1), "")
	bad := w.up.Hand(correlation, "bad.bin", "as said", "")
	w.up.Tamper(bad, "changed")
	w.up.Hand(correlation, "good.bin", "good", "")
	w.follow()
	w.fetch()
	h := w.handed()
	if h["good.bin"].State != "stored" || h["bad.bin"].State != "waiting" || !strings.Contains(h["bad.bin"].Reason, "not the file") ||
		h["large.bin"].State != "waiting" || !strings.Contains(h["large.bin"].Reason, "limit") {
		t.Fatalf("%+v", h)
	}
	// A large one is not asked for, and a wrong one a few times only.
	for range 3 {
		w.retry()
	}
	had := w.up.Downloads()
	w.retry()
	if h := w.handed()["bad.bin"]; h.State != "refused" || had != 5 || w.up.Downloads() != had {
		t.Errorf("%+v: %d downloads, then %d", h, had, w.up.Downloads())
	}
	limits(2)
	w.retry()
	if h := w.handed()["large.bin"]; h.State != "stored" || h.Reason != "" {
		t.Errorf("with a higher limit: %+v", h)
	}
}

func TestHandedOverFilesWithoutThePermission(t *testing.T) {
	w, correlation := working(t)
	w.up.GrantFiled(false)
	w.up.Hand(correlation, "a.bin", "a", "")
	w.follow()
	if n := w.fetch(); n != 1 {
		t.Fatalf("%d tries", n)
	}
	// Nothing was found: not asked again before a look lists it.
	if n := w.retry(); n != 0 {
		t.Errorf("%d tries without a look", n)
	}
	w.follow()
	if n := w.fetch(); n != 1 {
		t.Errorf("%d tries after a look", n)
	}
	// And not at once after that.
	w.follow()
	if n := w.fetch(); n != 0 {
		t.Errorf("%d tries at once", n)
	}
	if h := w.handed()["a.bin"]; h.State != "waiting" || !strings.Contains(h.Reason, "attachment:read_own") {
		t.Fatalf("%+v", h)
	}
	// The rest goes on.
	w.up.Triage(correlation, "done", "", "done")
	w.follow()
	if d := w.get(w.admin, "ORB-1"); d.State != board.Done {
		t.Errorf("the task is %s", d.State)
	}
	w.up.GrantFiled(true)
	w.retry()
	if h := w.handed()["a.bin"]; h.State != "stored" {
		t.Errorf("%+v", h)
	}
}

// A SpaceMan that cannot hand files over says nothing of them, and the settings
// say why.
func TestOlderSpaceMan(t *testing.T) {
	w, correlation := working(t)
	w.up.SetVersion("0.1.34")
	w.up.Hand(correlation, "a.bin", "a", "")
	w.follow()
	if d := w.get(w.admin, "ORB-1"); len(d.Handed) != 0 || d.UpstreamState != "in_progress" {
		t.Errorf("%+v", d)
	}
	var status struct {
		InboxError string `json:"inbox_error"`
		FilesNote  string `json:"files_note"`
	}
	w.admin.Want(200, "GET", "/api/v1/spaceman/status", nil, &status)
	if status.InboxError != "" || !strings.Contains(status.FilesNote, "0.1.35") {
		t.Errorf("%+v", status)
	}
	w.up.SetVersion("v0.1.35")
	status.FilesNote = ""
	w.admin.Want(200, "GET", "/api/v1/spaceman/status", nil, &status)
	if status.FilesNote != "" {
		t.Errorf("%+v", status)
	}
}

// An item that another token filed is unknown to this one: what is here stays.
func TestHandedOverFilesAfterANewToken(t *testing.T) {
	w, correlation := working(t)
	w.up.Hand(correlation, "a.bin", "a", "")
	w.follow()
	w.fetch()
	w.connect(spacemantest.InboxToken + "2")
	w.follow()
	if h := w.handed()["a.bin"]; h.State != "stored" {
		t.Errorf("%+v", h)
	}
}

// The cleanup leaves the files of open tasks, and takes those of closed ones.
func TestHandedOverFilesAreCleanedUp(t *testing.T) {
	w, correlation := working(t)
	w.up.Hand(correlation, "a.bin", "a", "")
	w.follow()
	w.fetch()
	h := w.handed()["a.bin"]
	w.exec(`UPDATE files SET created_at = 1`)
	retain := func(gone bool, when string) {
		t.Helper()
		if err := w.Files.Retain(t.Context(), 1); err != nil || w.gone(h.File.ID) != gone {
			t.Fatalf("%s: %v", when, err)
		}
	}
	retain(false, "of an open task")
	w.up.Triage(correlation, "done", "", "done")
	w.follow()
	retain(false, "closed just now")
	w.exec(`UPDATE tasks SET closed_at = 1`)
	retain(true, "closed long ago")
	// An administrator's cleanup leaves those of open tasks too.
	w.exec(`UPDATE tasks SET closed_at = NULL`)
	kept := w.up.Hand(correlation, "b.bin", "b", "")
	w.follow()
	w.fetch()
	b := w.handed()["b.bin"]
	clean := w.Files.Module().Storage[0].Clean
	if done, err := clean(t.Context(), time.Now().Add(time.Minute)); err != nil || done.Count != 0 {
		t.Errorf("cleaned %+v, %v, of %s", done, err, kept)
	}
	w.exec(`UPDATE tasks SET closed_at = 1`)
	if done, err := clean(t.Context(), time.Now().Add(time.Minute)); err != nil || done.Count != 1 || !w.gone(b.File.ID) {
		t.Errorf("cleaned %+v, %v", done, err)
	}
	// Its name stays, and it is not fetched again.
	if h := w.handed()["a.bin"]; h.File == nil || h.File.State != "removed" || w.retry() != 0 {
		t.Errorf("%+v", h)
	}
}

// A task that nobody asked for in a chat has its files released on the task
// only. Another revision of what was seen is not released.
func TestReleaseFilesWithoutAChat(t *testing.T) {
	w, correlation := working(t)
	id := w.up.Hand(correlation, "a.txt", "first", "")
	w.up.Triage(correlation, "done", "", "done")
	w.follow()
	w.fetch()
	h := w.handed()["a.txt"]
	other := w.user("vera", "viewer", w.orbit, "viewer")
	if status, _ := w.content(other, h); status != 404 {
		t.Errorf("before: %d", status)
	}
	task := w.get(w.admin, "ORB-1").ID
	w.Release(w.admin, 409, task, "See the file.", 1, []board.Handed{h})
	w.Release(w.admin, 200, task, "See the file.", 0, []board.Handed{h})
	w.Release(w.admin, 409, task, "See the file.", 0, []board.Handed{h})
	r := w.get(w.admin, "ORB-1").Releases[0]
	if r.State != "not_posted" || len(r.Files) != 1 || r.Files[0].State != "not_posted" || r.Files[0].Reason == "" {
		t.Errorf("released %+v", r)
	}
	if status, got := w.content(other, h); status != 200 || got != "first" {
		t.Errorf("after: %d %q", status, got)
	}
	// Released, it stays although it is taken back.
	w.up.TakeBack(id)
	w.follow()
	w.exec(`UPDATE task_handovers SET gone_at = 1`)
	w.fetch()
	if status, _ := w.content(other, h); status != 200 {
		t.Errorf("taken back: %d", status)
	}
}
