package board_test

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

const (
	orbitUp   = "spc_01m9d27ymwed59kcc8p0yftccw"
	foremanUp = "spc_01m9d27ymwed59kcc8p0yftccx"
)

type world struct {
	*apptest.Server
	t              *testing.T
	up             *spacemantest.Fake
	admin          *apptest.Client
	orbit, foreman spaces.Space
}

func setup(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, Server: apptest.New(t), up: spacemantest.New(
		spacemantest.Space{ID: orbitUp, Slug: "orbit", Name: "Orbit", State: "active", Goals: "secret goals"},
		spacemantest.Space{ID: foremanUp, Slug: "foreman", Name: "Foreman", State: "active"})}
	w.admin = w.Admin()
	w.connect(spacemantest.InboxToken)
	w.orbit = w.space("orbit", "Orbit", "ORB", orbitUp)
	w.foreman = w.space("foreman", "Foreman", "FOR", foremanUp)
	return w
}

var upstream sync.Map // of *testing.T to address

func (w *world) connect(inbox string) {
	w.t.Helper()
	url, ok := upstream.Load(w.t)
	if !ok {
		url = w.up.Serve(w.t)
		upstream.Store(w.t, url)
	}
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": url, "read_token": spacemantest.ReadToken, "inbox_token": inbox}, nil)
}

func (w *world) space(slug, name, prefix, up string) (sp spaces.Space) {
	w.t.Helper()
	w.admin.Want(201, "POST", "/api/v1/spaces", map[string]any{"upstream_id": up, "slug": slug, "name": name, "task_prefix": prefix, "enabled": true,
		"participation": "members_only", "allow_proposals": true, "inquiry_access": "board_only", "notifications": map[string]bool{
			"created": false, "question": true, "approved": true, "rejected": true, "delivered": false, "completed": true}}, &sp)
	return sp
}

func (w *world) user(name, role string, in spaces.Space, as string) *apptest.Client {
	w.t.Helper()
	var u struct{ ID string }
	w.admin.Want(201, "POST", "/api/v1/users", map[string]any{"username": name, "roles": []string{role}, "password": apptest.AdminPassword}, &u)
	if as != "" {
		w.admin.Want(204, "PUT", "/api/v1/spaces/"+in.ID+"/members/"+u.ID, map[string]string{"role": as}, nil)
	}
	return w.SignIn(name, apptest.AdminPassword)
}

func proposal(title string) map[string]any {
	return map[string]any{"title": title, "description": "Mobile users cannot see it.", "type": "bug", "priority": "high", "acceptance_criteria": []string{"It is visible on a phone"}}
}

func (w *world) propose(c *apptest.Client, title string) (t board.Task) {
	w.t.Helper()
	c.Want(201, "POST", "/api/v1/spaces/orbit/tasks", proposal(title), &t)
	return t
}

func seen(t board.Task) map[string]any {
	return map[string]any{"revision": t.Revision, "version": t.Version}
}

func approval(t board.Task) map[string]any { return with(seen(t), "priority", t.Priority) }

func with(m map[string]any, k string, v any) map[string]any { m[k] = v; return m }

func (w *world) get(c *apptest.Client, key string) (d board.Detail) {
	w.t.Helper()
	c.Want(200, "GET", "/api/v1/tasks/"+key, nil, &d)
	return d
}

func (w *world) step() {
	w.t.Helper()
	if _, err := w.Board.DeliverNext(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
}

// due makes a waiting delivery due, ago after its first attempt.
func (w *world) due(ago string) {
	w.t.Helper()
	if _, err := w.Store.Write().ExecContext(w.t.Context(), `UPDATE deliveries SET next_attempt_at = 0, first_attempt_at = first_attempt_at - `+ago); err != nil {
		w.t.Fatal(err)
	}
}

func TestProposalToDone(t *testing.T) {
	w := setup(t)
	sarah, max := w.user("sarah", "viewer", w.orbit, "contributor"), w.user("max", "editor", w.orbit, "manager")

	task := w.propose(sarah, "  Notification panel is cut off  ")
	if task.Key != "ORB-1" || task.State != "proposed" || task.Title != "Notification panel is cut off" || !task.Mine || task.Delivery != "not_submitted" {
		t.Fatalf("proposed %+v", task)
	}
	sarah.Want(403, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
	if w.up.Posts() != 0 {
		t.Fatal("something was sent without an approval")
	}

	max.Want(200, "POST", "/api/v1/tasks/ORB-1/question", with(seen(task), "comment", "Which phones?"), &task)
	if task.State != "needs_information" {
		t.Fatalf("asked: %s", task.State)
	}
	sarah.Want(200, "POST", "/api/v1/tasks/ORB-1/comments", map[string]string{"body": "All small ones"}, &task)
	if task.State != "ready" || task.Comments != 2 {
		t.Fatalf("answered: %s, %d comments", task.State, task.Comments)
	}

	var p board.Payload
	max.Want(200, "GET", "/api/v1/tasks/ORB-1/approval", nil, &p)
	for _, private := range []string{"sarah", "Which phones", "All small"} {
		if strings.Contains(p.Body, private) {
			t.Errorf("SpaceMan would be told %q:\n%s", private, p.Body)
		}
	}
	max.Want(200, "POST", "/api/v1/tasks/ORB-1/approval", with(approval(task), "priority", "urgent"), &task)
	if task.State != "accepted" || task.Delivery != "pending" || task.Priority != "urgent" || task.SuggestedPriority != "high" {
		t.Fatalf("approved %+v", task)
	}
	w.step()
	got := w.get(sarah, "ORB-1")
	items := w.up.Items()
	if got.State != "in_spaceman" || got.Delivery != "delivered" || len(items) != 1 {
		t.Fatalf("delivered: %s, %s, %d items", got.State, got.Delivery, len(items))
	}
	if it := items[0]; it.SpaceID != orbitUp || it.Urgency != "urgent" || it.Body != strings.ReplaceAll(p.Body, "Priority: high", "") || it.CorrelationID != "spacemate:"+task.ID+":1" {
		t.Errorf("SpaceMan got %+v", it)
	}

	follow := func(want, state string) {
		t.Helper()
		if err := w.Board.Follow(t.Context()); err != nil {
			t.Fatal(err)
		}
		if d := w.get(sarah, "ORB-1"); d.UpstreamState != want || d.State != state {
			t.Errorf("upstream %s, state %s, want %s, %s", d.UpstreamState, d.State, want, state)
		}
	}
	correlation := items[0].CorrelationID
	follow("received", "in_spaceman")
	// An item somebody closed without a task is not finished work.
	w.up.Triage(correlation, "done", "Will look into it", "")
	follow("acknowledged", "in_spaceman")
	w.up.Triage(correlation, "done", "", "running")
	follow("in_progress", "in_spaceman")
	w.up.Triage(correlation, "done", "", "done")
	follow("completed", "done")
	if d := w.get(max, "ORB-1"); len(d.Submitted.References) != 2 || len(d.Reviews) != 2 {
		t.Errorf("references %+v, reviews %+v", d.Submitted.References, d.Reviews)
	}
	if d := w.get(sarah, "ORB-1"); len(d.Submitted.References) != 0 {
		t.Error("a contributor sees SpaceMan's internals")
	}
}

func TestIsolation(t *testing.T) {
	w := setup(t)
	sarah, eve := w.user("sarah", "viewer", w.orbit, "contributor"), w.user("eve", "editor", w.foreman, "manager")
	task := w.propose(sarah, "Secret project")
	for _, path := range []string{"/tasks/ORB-1", "/tasks/" + task.ID, "/tasks/ORB-1/status", "/tasks/ORB-1/comments", "/tasks/ORB-1/approval", "/spaces/orbit", "/tasks?space=orbit", "/activity?space=orbit",
		"/spaces/orbit/similar-tasks?text=secret"} {
		eve.Want(404, "GET", "/api/v1"+path, nil, nil)
	}
	eve.Want(404, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
	for _, path := range []string{"question", "reject", "ready"} {
		eve.Want(404, "POST", "/api/v1/tasks/ORB-1/"+path, with(seen(task), "comment", "x"), nil)
	}
	eve.Want(404, "POST", "/api/v1/spaces/orbit/tasks", proposal("x"), nil)
	var page struct{ Items []board.Task }
	eve.Want(200, "GET", "/api/v1/tasks?q=secret", nil, &page)
	var list struct{ Items []spaces.Visible }
	eve.Want(200, "GET", "/api/v1/spaces", nil, &list)
	if len(page.Items) != 0 || len(list.Items) != 1 || list.Items[0].Slug != "foreman" {
		t.Errorf("sees %d tasks, spaces %+v", len(page.Items), list.Items)
	}
	// A viewer reads and does not propose; the platform role alone gives nothing.
	vera := w.user("vera", "viewer", w.orbit, "viewer")
	vera.Want(200, "GET", "/api/v1/tasks/ORB-1", nil, nil)
	vera.Want(403, "POST", "/api/v1/spaces/orbit/tasks", proposal("x"), nil)
	vera.Want(403, "POST", "/api/v1/tasks/ORB-1/comments", map[string]string{"body": "x"}, nil)
	vera.Want(403, "POST", "/api/v1/tasks/ORB-1/withdraw", nil, nil)
	// A manager of the space without the role Reviewer cannot decide.
	mike := w.user("mike", "viewer", w.orbit, "manager")
	mike.Want(403, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
	// Goals and instructions of SpaceMan's agents stay out of discovery.
	res := w.admin.Do(t.Context(), "GET", "/api/v1/spaceman/spaces", nil, nil)
	defer func() { _ = res.Body.Close() }()
	b := make([]byte, 4096)
	n, _ := res.Body.Read(b)
	if res.StatusCode != 200 || strings.Contains(string(b[:n]), "secret goals") {
		t.Errorf("discovery: %d %s", res.StatusCode, b[:n])
	}
}

func TestTokensNeverApprove(t *testing.T) {
	w := setup(t)
	task := w.propose(w.admin, "Something")
	token := w.WithToken(w.admin.Token("*:*"))
	token.Want(403, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
	for _, path := range []string{"reject", "question", "ready"} {
		token.Want(403, "POST", "/api/v1/tasks/ORB-1/"+path, with(seen(task), "comment", "x"), nil)
	}
	// It proposes, and a repeated request makes one task.
	in := with(proposal("From a client"), "idempotency_key", "abc")
	var a, b board.Task
	token.Want(201, "POST", "/api/v1/spaces/orbit/tasks", in, &a)
	token.Want(201, "POST", "/api/v1/spaces/orbit/tasks", in, &b)
	if a.ID != b.ID || a.Source != "api" || a.State != "proposed" {
		t.Errorf("made %s and %s from %s", a.Key, b.Key, a.Source)
	}
	if w.get(w.admin, "ORB-1").State != "proposed" || w.up.Posts() != 0 {
		t.Error("a token decided")
	}
	w.admin.WithoutCSRF().Want(403, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
}

func TestClientPolicy(t *testing.T) {
	w := setup(t)
	w.propose(w.admin, "Something")
	raw := w.admin.Token("spaces:read", "tasks:read", "tasks:propose")
	var id string
	if err := w.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM auth_api_tokens`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	client := w.WithToken(raw)
	client.Want(200, "GET", "/api/v1/tasks/ORB-1", nil, nil)
	policy := map[string]any{"space_ids": []string{w.foreman.ID}, "inquiry_access": "disabled", "requests_per_hour": 1}
	client.Want(403, "PUT", "/api/v1/clients/"+id+"/policy", policy, nil)
	w.user("eve", "viewer", w.foreman, "viewer").Want(404, "PUT", "/api/v1/clients/"+id+"/policy", policy, nil)
	w.admin.Want(204, "PUT", "/api/v1/clients/"+id+"/policy", policy, nil)
	client.Want(404, "GET", "/api/v1/tasks/ORB-1", nil, nil)
	client.Want(201, "POST", "/api/v1/spaces/foreman/tasks", proposal("one"), nil)
	client.Want(429, "POST", "/api/v1/spaces/foreman/tasks", proposal("two"), nil)
}

func TestStaleApproval(t *testing.T) {
	w := setup(t)
	task := w.propose(w.admin, "Something")
	old := approval(task)
	w.admin.Put(200, "/api/v1/tasks/ORB-1", proposal("Something else entirely"), &task)
	w.admin.Want(409, "POST", "/api/v1/tasks/ORB-1/approval", old, nil)
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/approval", with(approval(task), "changes", proposal("Better words")), &task)
	if task.Revision != 3 || task.ApprovedRevision != 3 {
		t.Errorf("approved revision %d of %d", task.ApprovedRevision, task.Revision)
	}
	w.step()
	if it := w.up.Items(); len(it) != 1 || it[0].Title != "Better words" {
		t.Errorf("SpaceMan got %+v", it)
	}
	w.admin.Want(409, "POST", "/api/v1/tasks/ORB-1/withdraw", nil, nil)
	w.admin.Want(409, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
	if _, err := w.Store.Write().ExecContext(t.Context(), `UPDATE task_revisions SET title = 'x'`); err == nil {
		t.Error("a revision was changed")
	}
}

// Everybody decides at once: one wins, and SpaceMan gets at most one item.
func TestConcurrentDecisions(t *testing.T) {
	w := setup(t)
	max := w.user("max", "editor", w.orbit, "manager")
	for i := range 6 {
		task := w.propose(w.admin, fmt.Sprintf("Race %d", i))
		var wg sync.WaitGroup
		results := make([]int, 8)
		for n := range results {
			wg.Go(func() {
				c, path, body := w.admin, "approval", approval(task)
				if n%2 == 1 {
					c = max
				}
				switch n {
				case 6:
					path, body = "reject", seen(task)
				case 7:
					c, path, body = w.admin, "withdraw", nil
				}
				res := c.Do(t.Context(), "POST", "/api/v1/tasks/"+task.Key+"/"+path, body, nil)
				_ = res.Body.Close()
				results[n] = res.StatusCode
			})
		}
		wg.Wait()
		won := 0
		for _, r := range results {
			if r == 200 {
				won++
			} else if r != 409 {
				t.Errorf("answered %d", r)
			}
		}
		if won != 1 {
			t.Errorf("%d decisions won: %v", won, results)
		}
	}
	for range 8 {
		w.step()
	}
	seen := map[string]bool{}
	for _, it := range w.up.Items() {
		if seen[it.CorrelationID] {
			t.Errorf("SpaceMan got %s twice", it.CorrelationID)
		}
		seen[it.CorrelationID] = true
	}
}

func approved(t *testing.T) *world {
	w := setup(t)
	task := w.propose(w.admin, "Something")
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
	return w
}

func (w *world) delivery(want string, admin bool, items int) {
	w.t.Helper()
	d := w.get(w.admin, "ORB-1")
	if d.Submitted.State != want || d.NeedsAdmin != admin || len(w.up.Items()) != items {
		w.t.Fatalf("delivery is %s (needs a person: %v, %q) with %d items, want %s, %v, %d", d.Submitted.State, d.NeedsAdmin, d.Submitted.LastError, len(w.up.Items()), want, admin, items)
	}
}

func TestDeliveryLostAnswer(t *testing.T) {
	w := approved(t)
	// SpaceMan stores the item, and the answer is lost.
	w.up.Fault(func(rw http.ResponseWriter, before bool) bool {
		if !before {
			rw.WriteHeader(http.StatusBadGateway)
		}
		return !before
	})
	w.step()
	w.delivery("uncertain", false, 1)
	w.up.Fault(nil)
	w.step() // not due yet
	w.delivery("uncertain", false, 1)
	w.due("60000")
	w.step()
	w.delivery("delivered", false, 1)
	if w.up.Posts() != 1 {
		t.Errorf("sent %d times, though the item was there", w.up.Posts())
	}
}

func TestDeliveryNeverArrived(t *testing.T) {
	w := approved(t)
	w.up.Fault(func(rw http.ResponseWriter, before bool) bool {
		rw.WriteHeader(http.StatusInternalServerError)
		return before
	})
	w.step()
	w.delivery("uncertain", false, 0)
	w.up.Fault(nil)
	w.due("60000")
	w.step()
	w.delivery("delivered", false, 1)
}

func TestDeliveryTooOldToRepeat(t *testing.T) {
	w := approved(t)
	w.up.Fault(func(rw http.ResponseWriter, before bool) bool {
		rw.WriteHeader(http.StatusInternalServerError)
		return before
	})
	w.step()
	w.up.Fault(nil)
	w.due("25 * 3600000")
	w.step()
	w.delivery("uncertain", true, 0)
	w.step()
	w.delivery("uncertain", true, 0) // it waits for a person
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/delivery", map[string]string{"action": "send_again"}, nil)
	w.step()
	w.delivery("delivered", false, 1)
	w.admin.Want(409, "POST", "/api/v1/tasks/ORB-1/delivery", map[string]string{"action": "send_again"}, nil)
}

func TestDeliveryReplacedToken(t *testing.T) {
	w := approved(t)
	w.up.Fault(func(rw http.ResponseWriter, before bool) bool {
		if !before {
			rw.WriteHeader(http.StatusBadGateway)
		}
		return !before
	})
	w.step()
	w.up.Fault(nil)
	w.connect(spacemantest.InboxToken + "2")
	w.due("60000")
	w.step()
	w.delivery("uncertain", true, 1) // the new token cannot see the item
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/delivery", map[string]string{"action": "confirm", "inbox_item_id": w.up.Items()[0].ID}, nil)
	w.delivery("delivered", false, 1)
}

func TestDeliveryRefused(t *testing.T) {
	w := approved(t)
	w.up.Fault(func(rw http.ResponseWriter, before bool) bool {
		rw.WriteHeader(http.StatusUnprocessableEntity)
		return before
	})
	w.step()
	w.delivery("failed", false, 0)
	w.up.Fault(nil)
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/delivery", map[string]string{"action": "retry"}, nil)
	w.step()
	w.delivery("delivered", false, 1)
}

func TestDeliveryOutageAndRestart(t *testing.T) {
	w := approved(t)
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": "http://127.0.0.1:1"}, nil)
	w.step()
	w.delivery("retrying", false, 0)
	// The rest of the board works meanwhile.
	w.propose(w.admin, "Another")
	w.connect(spacemantest.InboxToken)
	// The server dies while it sends.
	if _, err := w.Store.Write().ExecContext(t.Context(), `UPDATE deliveries SET state = 'delivering'`); err != nil {
		t.Fatal(err)
	}
	w.Restart()
	w.admin = w.Admin()
	w.Work()
	apptest.Eventually(t, "recovery", func() bool { return w.get(w.admin, "ORB-1").Submitted.State == "uncertain" })
	w.due("60000")
	w.Board.Wake()
	apptest.Eventually(t, "delivery after a restart", func() bool { return w.get(w.admin, "ORB-1").State == "in_spaceman" })
	w.delivery("delivered", false, 1)
}

// Nothing was sent to a server with a certificate that is not trusted: the task
// waits, and is then sent without looking for it first.
func TestDeliveryUntrustedCertificate(t *testing.T) {
	w := approved(t)
	untrusted := httptest.NewTLSServer(w.up.Handler())
	t.Cleanup(untrusted.Close)
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": untrusted.URL}, nil)
	w.step()
	w.delivery("retrying", false, 0)
	if got := w.get(w.admin, "ORB-1").Submitted.LastError; got != "SpaceMan could not be reached: the certificate is not trusted." {
		t.Errorf("said %q", got)
	}
	w.connect(spacemantest.InboxToken)
	w.due("60000")
	w.step()
	w.delivery("delivered", false, 1)
}

func TestMoveAndDuplicate(t *testing.T) {
	w := setup(t)
	task := w.propose(w.admin, "Belongs elsewhere")
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/comments", map[string]string{"body": "Orbit internals"}, &task)
	eve := w.user("eve", "editor", w.foreman, "manager")
	max := w.user("max", "editor", w.orbit, "manager")
	max.Want(404, "POST", "/api/v1/tasks/ORB-1/move", with(seen(task), "space_id", w.foreman.ID), nil)
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/move", with(seen(task), "space_id", w.foreman.ID), &task)
	if task.Key != "FOR-1" || task.State != "proposed" || task.Revision != 2 || task.Comments != 0 {
		t.Errorf("moved %+v", task)
	}
	d := w.get(eve, "ORB-1") // the old key still finds it, for those who may see it
	if d.Key != "FOR-1" || strings.Contains(fmt.Sprint(d.History, d.Revisions), "internals") || len(d.Revisions) != 1 {
		t.Errorf("the new space sees %+v", d.History)
	}
	max.Want(404, "GET", "/api/v1/tasks/ORB-1", nil, nil)
	second := w.propose(w.admin, "Numbers are not used again")
	if second.Key != "ORB-2" {
		t.Errorf("key %s", second.Key)
	}
	third := w.propose(w.admin, "Numbers never repeat")
	var similar struct{ Items []board.Task }
	w.admin.Want(200, "GET", "/api/v1/spaces/orbit/similar-tasks?text=numbers+repeat&except="+third.ID, nil, &similar)
	if len(similar.Items) != 1 || similar.Items[0].Key != "ORB-2" {
		t.Errorf("similar: %+v", similar.Items)
	}
	w.admin.Want(422, "POST", "/api/v1/tasks/ORB-3/duplicate", with(seen(third), "of", "FOR-1"), nil)
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-3/duplicate", with(seen(third), "of", "ORB-2"), &third)
	if third.State != "duplicate" || third.DuplicateOf != "ORB-2" {
		t.Errorf("duplicate %+v", third)
	}
}

func TestList(t *testing.T) {
	w := setup(t)
	for i := range 5 {
		in := proposal(fmt.Sprintf("Task number %d", i))
		in["labels"], in["priority"] = []string{"ui"}, []string{"low", "urgent", "normal", "high", "low"}[i]
		w.admin.Want(201, "POST", "/api/v1/spaces/orbit/tasks", in, nil)
	}
	for _, sort := range []string{"priority", "-priority", "updated_at", "-created_at"} {
		seen, cursor := map[string]bool{}, ""
		for {
			var p struct {
				Items []board.Task
				Next  string `json:"next_cursor"`
			}
			w.admin.Want(200, "GET", "/api/v1/tasks?space=orbit&limit=2&label=ui&sort="+sort+"&cursor="+cursor, nil, &p)
			for _, x := range p.Items {
				if seen[x.Key] {
					t.Errorf("%s repeats %s", sort, x.Key)
				}
				seen[x.Key] = true
			}
			if cursor = p.Next; cursor == "" {
				break
			}
		}
		if len(seen) != 5 {
			t.Errorf("%s lists %d", sort, len(seen))
		}
	}
	for q, want := range map[string]int{"q=ORB-3": 1, "q=numb": 5, "q=%22+NOT+%2A": 0, "state=done": 0, "state=done&state=proposed&priority=low": 2, "mine=true": 5} {
		var p struct{ Items []board.Task }
		w.admin.Want(200, "GET", "/api/v1/tasks?"+q, nil, &p)
		if len(p.Items) != want {
			t.Errorf("%s finds %d, want %d", q, len(p.Items), want)
		}
	}
	var o board.Overview
	w.admin.Want(200, "GET", "/api/v1/overview", nil, &o)
	if o.ToReview != 5 || len(o.Spaces) != 2 || len(o.Activity) != 5 {
		t.Errorf("overview %+v", o)
	}
}

// How long the files of a task are kept counts from when it was closed, which
// neither archiving nor a comment moves.
func TestWhenATaskWasClosed(t *testing.T) {
	w := setup(t)
	max := w.user("max", "editor", w.orbit, "manager")
	task := w.propose(max, "Old idea")
	closed := func(step string, want bool) {
		t.Helper()
		var at sql.NullInt64
		if err := w.Store.Read().QueryRowContext(t.Context(), `SELECT closed_at FROM tasks WHERE id = ?`, task.ID).Scan(&at); err != nil || at.Valid != want || (task.State == "archived" && at.Int64 != 5) {
			t.Errorf("%s: closed at %v, %v", step, at, err)
		}
	}
	closed("proposed", false)
	max.Want(200, "POST", "/api/v1/tasks/ORB-1/reject", with(seen(task), "comment", "No need for it"), &task)
	closed("rejected", true)
	if _, err := w.Store.Write().ExecContext(t.Context(), `UPDATE tasks SET closed_at = 5`); err != nil {
		t.Fatal(err)
	}
	max.Want(200, "POST", "/api/v1/tasks/ORB-1/archive", with(seen(task), "comment", ""), &task)
	closed("archived", true)
	max.Want(200, "POST", "/api/v1/tasks/ORB-1/reopen", with(seen(task), "comment", "Asked again"), &task)
	closed("reopened", false)
}
