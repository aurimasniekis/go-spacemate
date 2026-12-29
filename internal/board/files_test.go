package board_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/files"
)

func (w *world) proposeWith(c *apptest.Client, title string, ids ...string) (t board.Task) {
	w.t.Helper()
	c.Want(201, "POST", "/api/v1/spaces/orbit/tasks", with(proposal(title), "file_ids", ids), &t)
	return t
}

// save edits a task that somebody opened as t; nil ids are left out.
func (w *world) save(status int, c *apptest.Client, t board.Task, ids []string) (out board.Task) {
	w.t.Helper()
	in := proposal(t.Title)
	if ids != nil {
		in["file_ids"] = ids
	}
	var body any
	if status == http.StatusOK {
		body = &out
	}
	c.Want(status, "PUT", "/api/v1/tasks/"+t.ID, in, body, http.Header{"If-Match": {t.ETag}})
	return out
}

func text(t *testing.T, c *apptest.Client, path string) (int, string) {
	t.Helper()
	res := c.Do(t.Context(), "GET", "/api/v1"+path, nil, nil)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}

func names(d board.Detail) string {
	out := []string{}
	for _, f := range d.Files {
		out = append(out, f.Name)
	}
	return strings.Join(out, " ")
}

func (w *world) gone(id string) bool {
	f, _, err := w.Files.Open(w.t.Context(), id, false)
	if err == nil {
		_ = f.Close()
	}
	return err != nil
}

func TestFilesAreInTheRevision(t *testing.T) {
	w := setup(t)
	sarah, max := w.user("sarah", "viewer", w.orbit, "contributor"), w.user("max", "editor", w.orbit, "manager")
	a, b := sarah.Upload("a.txt", []byte("aaa")), sarah.Upload("b.bin", []byte("\x00b"))
	task := w.proposeWith(sarah, "With files", b, a)
	if task.FileCount != 2 {
		t.Errorf("%d files", task.FileCount)
	}
	d := w.get(max, "ORB-1")
	if names(d) != "b.bin a.txt" || d.Files[0].Checked || !d.Files[1].Checked {
		t.Fatalf("files %+v", d.Files)
	}
	// Left out, they stay.
	task = w.save(200, sarah, task, nil)
	if d = w.get(max, "ORB-1"); names(d) != "b.bin a.txt" {
		t.Errorf("after another wording: %s", names(d))
	}
	// A reviewer takes one out and adds one: what was taken out is gone at once.
	c := max.Upload("c.txt", []byte("ccc"))
	task = w.save(200, max, task, []string{a, c})
	d = w.get(sarah, "ORB-1")
	if names(d) != "a.txt c.txt" || task.Revision != 3 || !w.gone(b) || w.gone(a) {
		t.Errorf("revision %d has %s", task.Revision, names(d))
	}
	if said := d.History[len(d.History)-1].Body; said != "changed the proposal to revision 3: added 1 file and removed 1 file" {
		t.Errorf("history: %s", said)
	}
	// The earlier revisions still say what they had.
	var had []string
	for _, r := range d.Revisions {
		s := ""
		for _, f := range r.Files {
			s += f.Name + " "
		}
		had = append(had, s)
	}
	if !slices.Equal(had, []string{"a.txt c.txt ", "b.bin a.txt ", "b.bin a.txt "}) || d.Revisions[2].Files[1].ID != a || d.Revisions[2].Files[1].Size != 3 || len(d.Revisions[2].Files[1].SHA256) != 64 {
		t.Errorf("revisions had %q", had)
	}
	// The audit log has IDs and no names.
	if _, log := text(t, w.admin, "/audit-events?target_id="+task.ID); !strings.Contains(log, b) || strings.Contains(log, "b.bin") {
		t.Errorf("audit log: %s", log)
	}
	w.save(200, sarah, task, []string{})
	if d = w.get(sarah, "ORB-1"); len(d.Files) != 0 || !w.gone(a) || !w.gone(c) {
		t.Errorf("an empty list left %s", names(d))
	}
}

// What a reviewer did not see cannot be approved.
func TestApprovalOfOtherFiles(t *testing.T) {
	w := setup(t)
	sarah, max := w.user("sarah", "viewer", w.orbit, "contributor"), w.user("max", "editor", w.orbit, "manager")
	a := sarah.Upload("a.bin", []byte("\x00a"))
	task := w.proposeWith(sarah, "With files", a)
	refused := func(step string, opened board.Task) {
		t.Helper()
		res := max.Do(t.Context(), "POST", "/api/v1/tasks/ORB-1/approval", approval(opened), nil)
		defer func() { _ = res.Body.Close() }()
		if b, _ := io.ReadAll(res.Body); res.StatusCode != 409 || !strings.Contains(string(b), "has changed") {
			t.Errorf("%s: %d %s", step, res.StatusCode, b)
		}
	}
	added := w.save(200, sarah, task, []string{a, sarah.Upload("late.bin", []byte("\x00late"))})
	refused("a file was added", task)
	removed := w.save(200, sarah, added, []string{a})
	refused("a file was removed", added)

	var p board.Payload
	max.Want(200, "GET", "/api/v1/tasks/ORB-1/approval", nil, &p)
	if len(p.Files) != 1 || p.Files[0].Name != "a.bin" || p.Files[0].Checked {
		t.Errorf("the preview has %+v", p.Files)
	}
	max.Want(200, "POST", "/api/v1/tasks/ORB-1/approval", with(approval(removed), "changes", proposal("Better words")), &task)
	if d := w.get(sarah, "ORB-1"); names(d) != "a.bin" || d.ApprovedRevision != 4 || len(d.Revisions[0].Files) != 1 {
		t.Errorf("approved with %s", names(d))
	}
	// Decided is decided.
	for _, c := range []*apptest.Client{sarah, max} {
		w.save(409, c, task, []string{})
	}
	if w.gone(a) {
		t.Error("the file of an approved task is gone")
	}
}

func TestWhoChangesFiles(t *testing.T) {
	w := setup(t)
	sarah, bob := w.user("sarah", "viewer", w.orbit, "contributor"), w.user("bob", "viewer", w.orbit, "contributor")
	vera, eve := w.user("vera", "viewer", w.orbit, "viewer"), w.user("eve", "editor", w.foreman, "manager")
	a := sarah.Upload("a.txt", []byte("a"))
	task := w.proposeWith(sarah, "Hers", a)
	w.save(403, bob, task, []string{a, bob.Upload("b.txt", []byte("b"))})
	w.save(403, vera, task, []string{})
	w.save(404, eve, task, []string{})

	// Only one's own uploads, each once, and never by knowing an ID.
	unused := sarah.Upload("unused.txt", []byte("u"))
	for id, why := range map[string]string{unused: files.FileGone, a: files.FileGone, "fil_none": files.FileGone} {
		res := bob.Do(t.Context(), "POST", "/api/v1/spaces/orbit/tasks", with(proposal("His"), "file_ids", []string{id}), nil)
		b, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != 422 || !strings.Contains(string(b), "body.file_ids[0]") || !strings.Contains(string(b), why) {
			t.Errorf("%s: %d %s", id, res.StatusCode, b)
		}
	}
	res := sarah.Do(t.Context(), "POST", "/api/v1/spaces/orbit/tasks", with(proposal("Hers again"), "file_ids", []string{a}), nil)
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 422 || !strings.Contains(string(b), files.FileSent) {
		t.Errorf("a file for a second task: %d %s", res.StatusCode, b)
	}
	w.save(422, sarah, task, []string{a, a})
	w.admin.Put(200, "/api/v1/settings/files", map[string]any{"file_mb": 1, "total_mb": 100, "message_files": 1, "task_files": 1, "person_daily_mb": 0}, nil)
	w.save(422, sarah, task, []string{a, unused})
	var limits files.Limits
	sarah.Want(200, "GET", "/api/v1/files/limits", nil, &limits)
	if limits.TaskFiles != 1 {
		t.Errorf("limits %+v", limits)
	}
	// Nothing of all this changed the task.
	if d := w.get(sarah, "ORB-1"); names(d) != "a.txt" || d.Revision != 1 {
		t.Errorf("revision %d with %s", d.Revision, names(d))
	}
	// Who may propose may upload, without the permission to ask the assistant.
	w.WithToken(sarah.Token("tasks:propose")).Upload("token.txt", []byte("t"))
}

func TestWhoSeesFiles(t *testing.T) {
	w := setup(t)
	sarah, max := w.user("sarah", "viewer", w.orbit, "contributor"), w.user("max", "editor", w.orbit, "manager")
	vera, eve := w.user("vera", "viewer", w.orbit, "viewer"), w.user("eve", "editor", w.foreman, "manager")
	a := sarah.Upload("a.txt", []byte("content"))
	task := w.proposeWith(sarah, "With a file", a)
	w.proposeWith(sarah, "Without")
	narrowed := func(space string) *apptest.Client {
		var issued struct{ Token, ID string }
		w.admin.Want(201, "POST", "/api/v1/auth/tokens", map[string]any{"name": space, "permissions": []map[string]string{{"object": "tasks", "action": "read"}}}, &issued)
		w.admin.Want(204, "PUT", "/api/v1/clients/"+issued.ID+"/policy", map[string]any{"space_ids": []string{space}, "inquiry_access": "disabled", "requests_per_hour": 0}, nil)
		return w.WithToken(issued.Token)
	}
	people := map[string]*apptest.Client{"requester": sarah, "manager": max, "viewer": vera, "other space": eve, "administrator": w.admin, "signed out": w.Anonymous(),
		"token for this space": narrowed(w.orbit.ID), "token for the other": narrowed(w.foreman.ID), "token for the assistant": w.WithToken(sarah.Token("assistant:use"))}
	check := func(step string, want map[string]int) {
		t.Helper()
		for who, status := range want {
			for _, path := range []string{"/tasks/ORB-1/files/" + a, "/tasks/" + task.ID + "/files/" + a, "/tasks/ORB-1/files/" + a + "?preview=true"} {
				got, body := text(t, people[who], path)
				if got != status || (body == "content") != (status == 200) {
					t.Errorf("%s, %s: %s: %d %s", step, who, path, got, body)
				}
			}
			if got, body := text(t, people[who], "/tasks/ORB-1"); got != status || strings.Contains(body, "a.txt") != (status == 200) {
				t.Errorf("%s, %s: the task: %d", step, who, got)
			}
		}
	}
	check("proposed", map[string]int{"requester": 200, "manager": 200, "viewer": 200, "other space": 404, "administrator": 200, "signed out": 401,
		"token for this space": 200, "token for the other": 404, "token for the assistant": 403})
	sarah.Want(404, "GET", "/api/v1/tasks/ORB-2/files/"+a, nil, nil)
	sarah.Want(404, "GET", "/api/v1/tasks/ORB-1/files/fil_none", nil, nil)

	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/move", with(seen(task), "space_id", w.foreman.ID), &task)
	check("moved", map[string]int{"requester": 404, "manager": 404, "viewer": 404, "other space": 200, "administrator": 200, "signed out": 401,
		"token for this space": 404, "token for the other": 200})
	max.Want(404, "GET", "/api/v1/tasks/ORB-1/approval", nil, nil)
	d := w.get(eve, task.Key)
	if names(d) != "a.txt" || len(d.Revisions) != 1 || len(d.Revisions[0].Files) != 1 || d.FileCount != 1 {
		t.Errorf("the new space sees %+v", d.Files)
	}
	// Its reviewers change them from now on.
	w.save(404, sarah, task, []string{})
	w.save(200, eve, task, []string{eve.Upload("theirs.txt", []byte("t"))})
}

// The content of a closed task goes after a time. Brought back, the task cannot
// be approved with a file that nobody can look at.
func TestApprovalWithoutContent(t *testing.T) {
	w := setup(t)
	max := w.user("max", "editor", w.orbit, "manager")
	task := w.proposeWith(max, "Old idea", max.Upload("old.bin", []byte("\x00")))
	id := w.get(max, "ORB-1").Files[0].ID
	max.Want(200, "POST", "/api/v1/tasks/ORB-1/reject", seen(task), &task)
	if err := w.Files.Retain(t.Context(), 90); err != nil || w.gone(id) {
		t.Fatalf("removed too early, %v", err)
	}
	if _, err := w.Store.Write().ExecContext(t.Context(), `UPDATE tasks SET closed_at = 5`); err != nil {
		t.Fatal(err)
	}
	if err := w.Files.Retain(t.Context(), 90); err != nil || !w.gone(id) {
		t.Fatalf("not removed, %v", err)
	}
	max.Want(200, "POST", "/api/v1/tasks/ORB-1/reopen", seen(task), &task)
	if d := w.get(max, "ORB-1"); names(d) != "old.bin" || d.Files[0].State != files.Removed {
		t.Errorf("reopened with %+v", d.Files)
	}
	max.Want(404, "GET", "/api/v1/tasks/ORB-1/files/"+id, nil, nil)
	res := max.Do(t.Context(), "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 409 || !strings.Contains(string(b), "“old.bin”") {
		t.Errorf("approved without the content: %d %s", res.StatusCode, b)
	}
	// Reopened, it is open: another file stays however old the task is.
	fresh := max.Upload("new.bin", []byte("\x00new"))
	task = w.save(200, max, task, []string{fresh})
	if err := w.Files.Retain(t.Context(), 90); err != nil || w.gone(fresh) {
		t.Errorf("the file of an open task was removed, %v", err)
	}
	max.Want(200, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
}

func TestDeletedConversationLeavesFilesOfTasks(t *testing.T) {
	w := setup(t)
	sarah := w.user("sarah", "viewer", w.orbit, "contributor")
	kept, other := sarah.Upload("kept.txt", []byte("kept")), sarah.Upload("other.txt", []byte("other"))
	var talk struct{ ID string }
	sarah.Want(201, "POST", "/api/v1/conversations", map[string]any{"space_id": "orbit", "text": "look", "file_ids": []string{kept, other}}, &talk)
	task := w.propose(sarah, "From a conversation")
	if err := w.Store.Tx(t.Context(), "test", func(tx *sqlitedb.Tx) error {
		return files.ToTask(context.WithoutCancel(t.Context()), tx, task.ID, "sarah", []string{kept})
	}); err != nil {
		t.Fatal(err)
	}
	sarah.Want(204, "DELETE", "/api/v1/conversations/"+talk.ID, nil, nil)
	if status, body := text(t, sarah, "/tasks/ORB-1/files/"+kept); status != 200 || body != "kept" || !w.gone(other) {
		t.Errorf("after the conversation: %d %s, the other is gone: %v", status, body, w.gone(other))
	}
}

// Several people change the files of what they opened at once: one is first,
// and the others are told.
func TestFilesChangedAtOnce(t *testing.T) {
	w := setup(t)
	sarah, max := w.user("sarah", "viewer", w.orbit, "contributor"), w.user("max", "editor", w.orbit, "manager")
	first := sarah.Upload("first.txt", []byte("1"))
	task := w.proposeWith(sarah, "Race", first)
	const n = 6
	ids, results := make([]string, n), make([]int, n+1)
	who := func(i int) *apptest.Client { return []*apptest.Client{sarah, max}[i%2] }
	for i := range n {
		ids[i] = who(i).Upload("x.txt", []byte{byte('a' + i)})
	}
	var wg sync.WaitGroup
	for i := range n + 1 {
		wg.Go(func() {
			c, method, path, body := max, "POST", "/approval", approval(task)
			if i < n {
				c, method, path, body = who(i), "PUT", "", with(proposal("Race"), "file_ids", []string{first, ids[i]})
			}
			res := c.Do(t.Context(), method, "/api/v1/tasks/ORB-1"+path, body, http.Header{"If-Match": {task.ETag}})
			_ = res.Body.Close()
			results[i] = res.StatusCode
		})
	}
	wg.Wait()
	won := slices.Index(results, 200)
	for i, r := range results {
		if i != won && r != 412 && r != 409 {
			t.Errorf("answered %d", r)
		}
	}
	want := []string{first}
	if won >= 0 && won < n {
		want = append(want, ids[won])
	}
	got := []string{}
	for _, f := range w.get(max, "ORB-1").Files {
		got = append(got, f.ID)
	}
	if won < 0 || slices.Contains(results[won+1:], 200) || !slices.Equal(got, want) {
		t.Errorf("answers %v, files %v, want %v", results, got, want)
	}
}
