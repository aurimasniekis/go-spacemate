package board_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/board"
)

// stored is a world with one delivered task and one file of it taken in.
func stored(t *testing.T) (*world, string, string, board.Handed) {
	t.Helper()
	w, correlation := working(t)
	id := w.up.Hand(correlation, "a.bin", "a", "first")
	w.follow()
	w.fetch()
	h := w.handed()["a.bin"]
	if h.State != "stored" {
		t.Fatalf("%+v", h)
	}
	return w, correlation, id, h
}

// still asserts that the file is shown and readable.
func (w *world) still(h board.Handed) {
	w.t.Helper()
	if _, ok := w.handed()[h.Name]; !ok {
		w.t.Error("not listed any more")
		return
	}
	if status, _ := w.content(w.admin, h); status != http.StatusOK {
		w.t.Errorf("reading it: %d", status)
	}
}

// hidden asserts that the file is taken back: not shown, not readable, but kept.
func (w *world) hidden(h board.Handed) {
	w.t.Helper()
	if _, ok := w.handed()[h.Name]; ok {
		w.t.Error("still listed")
	}
	if status, _ := w.content(w.admin, h); status != http.StatusNotFound || w.gone(h.File.ID) {
		w.t.Errorf("reading it: %d, content gone %v", status, w.gone(h.File.ID))
	}
}

func without(item map[string]any) any { delete(item, "requester_files"); return item }

// SpaceMan leaves out an empty list, so one answer hides a file and does not
// delete it: it returns with the next one that lists it.
func TestHandedOverFilesReturn(t *testing.T) {
	empty := func(item map[string]any) any { item["requester_files"] = []any{}; return item }
	for name, change := range map[string]func(map[string]any) any{"no list": without, "an empty list": empty} {
		t.Run(name, func(t *testing.T) {
			w, _, _, h := stored(t)
			w.up.Alter(change)
			w.follow()
			w.hidden(h)
			w.up.Alter(nil)
			w.follow()
			w.still(h)
			if n := w.retry(); n != 0 || w.up.Downloads() != 1 {
				t.Errorf("fetched again: %d tries, %d downloads", n, w.up.Downloads())
			}
		})
	}
}

func TestAnswersThatSayNothingOfFiles(t *testing.T) {
	for name, change := range map[string]func(map[string]any) any{
		"empty":          func(map[string]any) any { return map[string]any{} },
		"another item":   func(item map[string]any) any { item["id"] = "inb_other"; return without(item) },
		"no linked task": func(item map[string]any) any { delete(item, "linked_id"); return without(item) },
		"not a list":     func(item map[string]any) any { item["requester_files"] = map[string]any{}; return item },
		"null":           func(item map[string]any) any { item["requester_files"] = nil; return item },
		"another task":   func(item map[string]any) any { item["linked_id"] = "tsk_other"; return without(item) },
		"a null entry":   func(item map[string]any) any { item["requester_files"] = []any{nil}; return item },
	} {
		t.Run(name, func(t *testing.T) {
			w, _, _, h := stored(t)
			w.up.Alter(change)
			w.follow()
			w.still(h)
		})
	}
	t.Run("an older SpaceMan", func(t *testing.T) {
		w, _, _, h := stored(t)
		w.up.SetVersion("0.1.34")
		w.follow()
		w.still(h)
	})
}

// The item shows the files of the task it is linked to now.
func TestHandedOverFilesOfAnotherTask(t *testing.T) {
	w, correlation, _, h := stored(t)
	// Without a link, and then with another one.
	w.up.Unlink(correlation)
	w.follow()
	w.still(h)
	w.up.Triage(correlation, "in_progress", "", "running")
	w.follow()
	w.still(h)
	w.up.Hand(correlation, "b.bin", "b", "")
	w.follow()
	w.fetch()
	w.still(h)
	if b := w.handed()["b.bin"]; b.State != "stored" {
		t.Errorf("of the other task: %+v", b)
	}
}

// After 30 days SpaceMan may have cleaned up.
func TestHandedOverFilesThatSpaceManCleanedUp(t *testing.T) {
	w, _, id, h := stored(t)
	w.exec(`UPDATE task_handovers SET handed_over_at = handed_over_at - 31 * 86400000`)
	w.up.TakeBack(id)
	w.follow()
	w.still(h)
}

func TestHandedOverAnew(t *testing.T) {
	w, _, _, _ := stored(t)
	item := func(change func(entry map[string]any)) {
		w.up.Alter(func(item map[string]any) any {
			change(item["requester_files"].([]any)[0].(map[string]any))
			return item
		})
		w.follow()
	}
	item(func(e map[string]any) { e["caption"] = "second" })
	if h := w.handed()["a.bin"]; h.Caption != "second" || h.State != "stored" {
		t.Errorf("%+v", h)
	}
	// A refused one is tried again when it is handed over anew.
	w.exec(`UPDATE task_handovers SET state = 'refused', reason = 'no', wrong = 3, file_id = NULL`)
	item(func(e map[string]any) { e["handed_over_at"] = "2099-01-01T00:00:00Z" })
	w.fetch()
	if h := w.handed()["a.bin"]; h.State != "stored" || h.Reason != "" {
		t.Errorf("%+v", h)
	}
}

// One wrong answer, as a maintenance page, does not refuse a file for good.
func TestHandedOverFileBehindAMaintenancePage(t *testing.T) {
	w, correlation := working(t)
	id := w.up.Hand(correlation, "a.bin", "content", "")
	w.up.Tamper(id, "<html>Back soon</html>")
	w.follow()
	w.fetch()
	if h := w.handed()["a.bin"]; h.State != "waiting" || !strings.Contains(h.Reason, "tries again") {
		t.Fatalf("%+v", h)
	}
	if n := w.fetch(); n != 0 {
		t.Errorf("tried again at once: %d", n)
	}
	w.up.Tamper(id, "content")
	w.retry()
	if h := w.handed()["a.bin"]; h.State != "stored" {
		t.Errorf("%+v", h)
	}
}

// delivered files a second and a third task, and returns what SpaceMate says of
// each of the three.
func (w *world) three() []string {
	w.t.Helper()
	keys := []string{"ORB-1", "ORB-2", "ORB-3"}
	for _, key := range keys[1:] {
		task := w.propose(w.admin, "Another "+key)
		w.admin.Want(200, "POST", "/api/v1/tasks/"+key+"/approval", approval(task), nil)
		w.step()
	}
	for _, i := range w.up.Items() {
		w.up.Triage(i.CorrelationID, "in_progress", "", "running")
	}
	return keys
}

// An entry that cannot be read holds up no task.
func TestUnreadableListOfFiles(t *testing.T) {
	w, correlation, _, h := stored(t)
	keys := w.three()
	for _, i := range w.up.Items() {
		if i.CorrelationID != correlation {
			w.up.Triage(i.CorrelationID, "done", "", "done")
		}
	}
	w.up.Alter(func(item map[string]any) any {
		if item["correlation_id"] == correlation {
			item["requester_files"] = []any{map[string]any{"attachment_id": "att_x", "name": "secretname", "size": "seven"}}
		}
		return item
	})
	w.follow()
	for _, key := range keys[1:] {
		if d := w.get(w.admin, key); d.State != board.Done {
			t.Errorf("%s is %s", key, d.State)
		}
	}
	w.still(h)
	if strings.Contains(w.Logs(), "secretname") || !strings.Contains(w.Logs(), "cannot be read") {
		t.Errorf("the log: %s", w.Logs())
	}
}

// A finished item that always fails does not hold up the other finished ones.
func TestFailingFinishedItem(t *testing.T) {
	w, correlation := working(t)
	w.three()
	items := w.up.Items()
	for _, i := range items {
		w.up.Triage(i.CorrelationID, "done", "", "done")
	}
	w.follow()
	var other string
	for _, i := range items {
		if i.CorrelationID != correlation {
			other = i.CorrelationID
		}
	}
	w.up.Hand(other, "late.txt", "late", "")
	w.up.Alter(func(item map[string]any) any {
		if item["correlation_id"] == correlation {
			return nil
		}
		return item
	})
	// It is asked first.
	w.exec(`UPDATE deliveries SET checked_at = CASE correlation_id WHEN '` + correlation + `' THEN 0 ELSE 1 END`)
	if err := w.Board.Follow(t.Context()); err == nil {
		t.Error("the failure is not said")
	}
	if n := w.Value(`SELECT count(*) FROM task_handovers`); n != "1" {
		t.Errorf("%v files", n)
	}
}

// A SpaceMan that lists what was taken back says it for certain: the copy goes
// at once, unless the file was released. Nothing else that it says deletes one.
func TestHandedOverFilesThatSpaceManSaysWereTakenBack(t *testing.T) {
	w, correlation := working(t)
	w.up.SetVersion("0.1.36")
	ids := map[string]string{}
	for _, name := range []string{"taken.txt", "released.txt", "unsaid.txt"} {
		ids[name] = w.up.Hand(correlation, name, name, "")
	}
	w.up.Triage(correlation, "done", "", "done")
	w.follow()
	w.fetch()
	h := w.handed()
	task := w.get(w.admin, "ORB-1").ID
	w.Release(w.admin, 200, task, "See the file.", 0, []board.Handed{h["released.txt"]})

	w.up.TakeBack(ids["unsaid.txt"])
	entry := func(task any) []any {
		return []any{map[string]any{"attachment_id": ids["unsaid.txt"], "task_id": task, "taken_back_at": "2027-01-01T00:00:00Z"}}
	}
	// A list that cannot be read, or of another task, deletes nothing.
	for _, list := range []any{map[string]any{}, nil, []any{7}, append(entry("done"), 7), entry("tsk_other")} {
		w.up.Alter(func(item map[string]any) any { item["requester_files_taken_back"] = list; return item })
		w.follow()
		w.hidden(h["unsaid.txt"])
	}
	// Nor does a file that is in neither list, which also needs no version.
	w.up.Alter(func(item map[string]any) any { item["requester_files_taken_back"] = []any{}; return item })
	w.follow()
	w.hidden(h["unsaid.txt"])
	w.up.Alter(nil)

	// What is said deletes, also what was hidden already, and after 30 days.
	w.exec(`UPDATE task_handovers SET handed_over_at = handed_over_at - 31 * 86400000`)
	w.up.TakeBack(ids["taken.txt"])
	w.up.TakeBack(ids["released.txt"])
	w.follow()
	for _, name := range []string{"taken.txt", "unsaid.txt"} {
		if !w.gone(h[name].File.ID) {
			t.Errorf("%s is still here", name)
		}
	}
	if _, ok := w.handed()["released.txt"]; ok {
		t.Error("a released one that was taken back is still offered")
	}
	if status, got := w.content(w.admin, h["released.txt"]); status != http.StatusOK || got != "released.txt" {
		t.Errorf("the released one: %d %q", status, got)
	}
}

// Points of the review of the take-over.
func TestHandedOverFilesSmallPoints(t *testing.T) {
	w, correlation := working(t)
	limit := func(files int) {
		w.admin.Put(200, "/api/v1/settings/files", map[string]any{"file_mb": 10, "total_mb": 100, "message_files": 10, "task_files": files, "person_daily_mb": 100}, nil)
	}
	// A file that is hidden does not count towards the files of a task.
	limit(1)
	first := w.up.Hand(correlation, "first.bin", "first", "")
	w.follow()
	w.fetch()
	w.up.TakeBack(first)
	w.up.Hand(correlation, "second.bin", "second", "")
	w.follow()
	w.fetch()
	if h := w.handed()["second.bin"]; h.State != "stored" {
		t.Errorf("beside a hidden one: %+v", h)
	}
	limit(20)

	// One that SpaceMan did not give and does not list any more is given up in
	// the end, also when it is too old to be hidden.
	w.up.GrantFiled(false)
	missing := w.up.Hand(correlation, "missing.bin", "missing", "")
	w.follow()
	w.fetch()
	w.exec(`UPDATE task_handovers SET handed_over_at = handed_over_at - 31 * 86400000`)
	w.up.TakeBack(missing)
	w.follow()
	w.fetch()
	if h := w.handed()["missing.bin"]; h.State != "waiting" {
		t.Errorf("at first: %+v", h)
	}
	w.exec(`UPDATE task_handovers SET seen_at = seen_at - 31 * 86400000`)
	w.fetch()
	if h := w.handed()["missing.bin"]; h.State != "refused" || h.Reason == "" {
		t.Errorf("after 30 days: %+v", h)
	}
	w.up.GrantFiled(true)

	// The failure of a download says nothing of a file that was handed over
	// anew while it ran.
	changed := w.up.Hand(correlation, "changed.bin", "as said", "")
	w.up.Tamper(changed, "changed")
	w.follow()
	w.exec(`UPDATE task_handovers SET wrong = 3 WHERE name = 'changed.bin'`)
	w.up.OnDownload(func() {
		w.exec(`UPDATE task_handovers SET handed_over_at = handed_over_at + 1000 WHERE name = 'changed.bin'`)
	})
	if _, err := w.Board.FetchNext(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.up.OnDownload(nil)
	if h := w.handed()["changed.bin"]; h.State != "waiting" || h.Reason != "" {
		t.Errorf("handed over anew: %+v", h)
	}
}

// A list of what was taken back deletes only beside a list of files that reads:
// an answer that is half there is not believed.
func TestTakenBackBesideNoListOfFiles(t *testing.T) {
	for name, change := range map[string]func(map[string]any) any{
		"missing":     without,
		"null":        func(item map[string]any) any { item["requester_files"] = nil; return item },
		"unreadable":  func(item map[string]any) any { item["requester_files"] = map[string]any{}; return item },
		"a bad entry": func(item map[string]any) any { item["requester_files"] = []any{7}; return item },
	} {
		t.Run(name, func(t *testing.T) {
			w, correlation := working(t)
			w.up.SetVersion("0.1.36")
			id := w.up.Hand(correlation, "a.bin", "a", "")
			w.follow()
			w.fetch()
			h := w.handed()["a.bin"]
			w.up.TakeBack(id)
			w.up.Alter(change)
			w.follow()
			if w.gone(h.File.ID) {
				t.Fatal("deleted")
			}
			w.up.Alter(nil)
			w.follow()
			if !w.gone(h.File.ID) {
				t.Error("still here after a whole answer")
			}
		})
	}
}

// A file that was given up has another try when SpaceMan lists it, at most once
// a day.
func TestGivenUpFileIsTriedAgain(t *testing.T) {
	w, correlation := working(t)
	w.up.GrantFiled(false)
	w.up.Hand(correlation, "late.bin", "late", "")
	w.follow()
	w.fetch()
	w.exec(`UPDATE task_handovers SET seen_at = seen_at - 31 * 86400000`)
	w.follow()
	w.retry()
	refused := func(downloads int) {
		t.Helper()
		if h := w.handed()["late.bin"]; h.State != "refused" || w.up.Downloads() != downloads {
			t.Fatalf("%+v, %d downloads, want %d", h, w.up.Downloads(), downloads)
		}
	}
	refused(2)
	// Listed all the time: nothing more until a day has passed.
	for range 3 {
		w.follow()
		w.fetch()
	}
	refused(2)
	day := func() { w.exec(`UPDATE task_handovers SET next_attempt_at = next_attempt_at - 86400000`) }
	day()
	for range 3 {
		w.follow()
		w.fetch()
	}
	refused(3)
	day()
	w.up.GrantFiled(true)
	w.follow()
	w.fetch()
	if h := w.handed()["late.bin"]; h.State != "stored" || h.Reason != "" {
		t.Errorf("after the permission: %+v", h)
	}
}
