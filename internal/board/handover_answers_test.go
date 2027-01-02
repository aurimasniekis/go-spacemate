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
