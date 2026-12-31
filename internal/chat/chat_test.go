package chat_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/app"
	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/files"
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
	brain          *apptest.Brain
	admin, sarah   *apptest.Client
	orbit, foreman spaces.Space
}

func setup(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, brain: &apptest.Brain{}, up: spacemantest.New(
		spacemantest.Space{ID: orbitUp, Slug: "orbit", Name: "Orbit", State: "active", Goals: "secret goals"},
		spacemantest.Space{ID: foremanUp, Slug: "foreman", Name: "Foreman", State: "active"})}
	w.up.File(orbitUp, "coder", "docs/export.md", "# Export\n\nThe calendar export writes ICS files.\n\nThe key is sk-ant-abcdefgh12345678.")
	w.up.File(orbitUp, "coder", "notes/servers.md", "The calendar export runs on 10.0.0.7.")
	w.up.File(foremanUp, "coder", "docs/export.md", "Foreman exports nothing.")
	w.Server = apptest.NewWith(t, func(o *app.Options) { o.Runtime = w.brain })
	w.admin = w.Admin()
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": w.up.Serve(t), "read_token": spacemantest.ReadToken, "inbox_token": spacemantest.InboxToken}, nil)
	w.orbit, w.foreman = w.space("orbit", "ORB", orbitUp), w.space("foreman", "FOR", foremanUp)
	w.assistant(nil)
	var u struct{ ID string }
	w.admin.Want(201, "POST", "/api/v1/users", map[string]any{"username": "sarah", "roles": []string{"viewer"}, "password": apptest.AdminPassword}, &u)
	w.admin.Want(204, "PUT", "/api/v1/spaces/"+w.orbit.ID+"/members/"+u.ID, map[string]string{"role": "contributor"}, nil)
	w.sarah = w.SignIn("sarah", apptest.AdminPassword)
	return w
}

func (w *world) space(slug, prefix, up string) (sp spaces.Space) {
	w.admin.Want(201, "POST", "/api/v1/spaces", map[string]any{"upstream_id": up, "slug": slug, "name": slug, "task_prefix": prefix, "enabled": true, "participation": "members_only", "allow_proposals": true,
		"inquiry_access": "documentation", "knowledge": []map[string]any{{"role": "coder", "pattern": "docs/*.md", "level": "documentation"}},
		"notifications": map[string]bool{"created": true, "question": true, "approved": true, "rejected": true, "delivered": false, "completed": true}}, &sp)
	return sp
}

func (w *world) assistant(change map[string]any) {
	v := map[string]any{"enabled": true, "binary": "", "auth": "host_login", "model": "", "system_prompt": "Be brief.", "timeout_seconds": 60, "max_turns": 10, "max_cost_usd": 1, "concurrency": 4,
		"max_context_chars": 60000, "max_answer_chars": 12000, "person_hourly_limit": 0, "space_hourly_limit": 0, "summarize_long_talks": true}
	for k, x := range change {
		v[k] = x
	}
	w.admin.Put(200, "/api/v1/settings/assistant", v, nil)
}

func (w *world) start(c *apptest.Client, text string) (th chat.Thread) {
	w.t.Helper()
	c.Want(201, "POST", "/api/v1/conversations", map[string]string{"space_id": "orbit", "text": text}, &th)
	return th
}

func (w *world) answered(c *apptest.Client, id string, n int) (th chat.Thread) {
	w.t.Helper()
	apptest.Eventually(w.t, "the answer", func() bool {
		c.Want(200, "GET", "/api/v1/conversations/"+id, nil, &th)
		done := 0
		for _, r := range th.Requests {
			if r.State != "queued" && r.State != "running" {
				done++
			}
		}
		return done >= n
	})
	return th
}

func TestWebConversation(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.Work()
	go1 := make(chan struct{})
	w.brain.Think(func(t *apptest.Turn) string {
		<-go1
		return "It writes ICS. " + t.Call("search_space_knowledge", map[string]any{"question": "calendar export key"}) + t.Call("read_space_document", map[string]any{"document": "coder/notes/servers.md"})
	})
	th := w.start(w.sarah, "how does the export work?")
	if !th.Working || !th.Private || !th.Mine {
		t.Errorf("started %+v", th.Conversation)
	}
	stream := w.sarah.Do(t.Context(), "GET", "/api/v1/conversations/"+th.ID+"/stream", nil, nil)
	defer func() { _ = stream.Body.Close() }()
	close(go1)
	saw := ""
	for sc := bufio.NewScanner(stream.Body); sc.Scan() && !strings.Contains(saw, `"done":true`); {
		saw += sc.Text() + "\n"
	}
	if !strings.Contains(saw, `"tool":"search_space_knowledge"`) || !strings.Contains(saw, `"delta":"It writes ICS.`) {
		t.Errorf("the stream: %s", saw)
	}
	th = w.answered(w.sarah, th.ID, 1)
	answer := th.Messages[len(th.Messages)-1].Text
	for _, want := range []string{"writes ICS files", "no such document", "Sources: coder/docs/export.md", "[removed]"} {
		if !strings.Contains(answer, want) {
			t.Errorf("without %q: %s", want, answer)
		}
	}
	for _, never := range []string{"10.0.0.7", "sk-ant-", "Foreman", "servers.md\"", "secret goals"} {
		if strings.Contains(answer, never) {
			t.Errorf("told %q: %s", never, answer)
		}
	}
	if sys := w.brain.Last().System; !strings.Contains(sys, "Be brief.") || strings.Contains(sys, "secret goals") {
		t.Errorf("system prompt: %s", sys)
	}
	w.brain.Think(func(*apptest.Turn) string { return "Yes." })
	w.sarah.Want(200, "POST", "/api/v1/conversations/"+th.ID+"/messages", map[string]string{"text": "really?"}, nil)
	w.answered(w.sarah, th.ID, 2)
	if p := w.brain.Last().Prompt; !strings.Contains(p, "how does the export work") || !strings.Contains(p, `"kind":"you"`) {
		t.Errorf("prompt: %s", p)
	}

	// Private: administrators need the permission, a reason, and leave a trace.
	w.admin.Want(404, "GET", "/api/v1/conversations/"+th.ID, nil, nil)
	w.admin.Want(404, "POST", "/api/v1/conversations/"+th.ID+"/messages", map[string]string{"text": "x"}, nil)
	w.sarah.Want(403, "POST", "/api/v1/conversations/"+th.ID+"/inspect", map[string]string{"reason": "curious me"}, nil)
	w.admin.Want(422, "POST", "/api/v1/conversations/"+th.ID+"/inspect", map[string]string{"reason": ""}, nil)
	w.admin.Want(200, "POST", "/api/v1/conversations/"+th.ID+"/inspect", map[string]string{"reason": "the answer was odd"}, nil)
	res := w.admin.Do(t.Context(), "GET", "/api/v1/audit-events?action=conversation.inspect", nil, nil)
	defer func() { _ = res.Body.Close() }()
	if log, err := io.ReadAll(res.Body); err != nil || !strings.Contains(string(log), "the answer was odd") {
		t.Errorf("the audit log: %s, %v", log, err)
	}
	w.sarah.Want(204, "DELETE", "/api/v1/conversations/"+th.ID, nil, nil)
	w.sarah.Want(404, "GET", "/api/v1/conversations/"+th.ID, nil, nil)
}

// A deletion reaches the pages of its person, though by then nobody can read
// what was deleted, and nobody else's.
func TestDeletionIsHeardOfByItsPersonOnly(t *testing.T) {
	t.Parallel()
	w := setup(t)
	th := w.start(w.sarah, "what is new?")

	listen := func(c *apptest.Client) *bufio.Scanner {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		t.Cleanup(cancel)
		res := c.Do(ctx, "GET", "/api/v1/changes?live=1", nil, nil)
		t.Cleanup(func() { _ = res.Body.Close() })
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() && sc.Text() != "event: position" {
		}
		return sc
	}
	// until reads to the first change that holds mark and returns what came.
	until := func(sc *bufio.Scanner, mark string) (got string) {
		t.Helper()
		for sc.Scan() {
			got += sc.Text() + "\n"
			if strings.Contains(sc.Text(), mark) {
				return got
			}
		}
		t.Fatalf("no %s in the stream: %q, %v", mark, got, sc.Err())
		return got
	}
	hers, others := listen(w.sarah), listen(w.admin)

	w.sarah.Want(204, "DELETE", "/api/v1/conversations/"+th.ID, nil, nil)
	until(hers, `"type":"conversation","id":"`+th.ID+`","action":"deleted"`)
	// Something the other may hear of, to know how far that stream is.
	w.assistant(nil)
	if got := until(others, `"type":"settings"`); strings.Contains(got, th.ID) {
		t.Errorf("somebody else heard of it: %s", got)
	}
}

// A page asks for the changes of the last seconds when it connects. Who hears of
// what is the same for those as for new ones.
func TestReplayedDeletionIsHeardOfByItsPersonOnly(t *testing.T) {
	t.Parallel()
	w := setup(t)
	th := w.start(w.sarah, "what is new?")
	w.sarah.Want(204, "DELETE", "/api/v1/conversations/"+th.ID, nil, nil)

	// replay opens a stream that looks back over all of the above and returns
	// what it sends up to the newest change there was. news makes a change that
	// c hears of, which is how to know that the replay is over.
	replay := func(c *apptest.Client, news func()) (got string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		t.Cleanup(cancel)
		res := c.Do(ctx, "GET", "/api/v1/changes?live=1&within=300", nil, nil)
		t.Cleanup(func() { _ = res.Body.Close() })
		var event string
		var latest int64
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if name, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				event = name
				continue
			}
			data, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var d struct {
				Seq    int64 `json:"seq"`
				Within int64 `json:"within"`
				Latest int64 `json:"latest"`
			}
			if err := json.Unmarshal([]byte(data), &d); err != nil {
				t.Fatalf("data of %s: %s: %v", event, data, err)
			}
			switch event {
			case "position":
				if d.Within != 300 {
					t.Fatalf("the server did not look back: %s", data)
				}
				latest = d.Latest
				news()
			case "change":
				if d.Seq > latest {
					return got
				}
				got += data + "\n"
			}
		}
		t.Fatalf("the stream ended: %q, %v", got, sc.Err())
		return got
	}

	if got := replay(w.sarah, func() { w.start(w.sarah, "and now?") }); !strings.Contains(got, `"type":"conversation","id":"`+th.ID+`","action":"deleted"`) {
		t.Errorf("its person did not hear of the deletion: %s", got)
	}
	if got := replay(w.admin, func() { w.assistant(nil) }); strings.Contains(got, th.ID) {
		t.Errorf("somebody else heard of it: %s", got)
	}
}

// What the model can reach is one space, with the rights of whoever asks and
// never those of a reviewer.
func TestAssistantCannotEscape(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.Work()
	var secret board.Task
	w.admin.Want(201, "POST", "/api/v1/spaces/foreman/tasks", map[string]any{"title": "Secret of foreman", "description": "", "type": "bug", "priority": "low"}, &secret)
	w.admin.Want(201, "POST", "/api/v1/spaces/orbit/tasks", map[string]any{"title": "Of the admin", "description": "", "type": "bug", "priority": "low"}, nil)
	out := map[string]string{}
	w.brain.Think(func(t *apptest.Turn) string {
		out["other"] = t.Call("get_task", map[string]any{"key": "FOR-1"})
		out["id"] = t.Call("get_task", map[string]any{"key": secret.ID})
		out["search"] = t.Call("search_tasks", map[string]any{"words": "foreman"})
		out["argument"] = t.Call("list_tasks", map[string]any{"space": "foreman"})
		out["edit"] = t.Call("update_task_proposal", map[string]any{"key": "ORB-1", "title": "Changed", "description": ""})
		out["withdraw"] = t.Call("withdraw_task_proposal", map[string]any{"key": "ORB-1"})
		for range 6 {
			out["last"] = t.Propose("Task "+string(rune('a'+len(out["n"]))), "")
			out["n"] += "x"
		}
		return "done"
	})
	// Even an administrator's assistant gets no reviewer's rights.
	for _, c := range []*apptest.Client{w.sarah, w.admin} {
		clear(out)
		w.answered(c, w.start(c, "try everything").ID, 1)
		for _, k := range []string{"other", "id"} {
			if !strings.HasPrefix(out[k], "error") {
				t.Errorf("%s: %s", k, out[k])
			}
		}
		if out["search"] != "[]" || strings.Contains(out["argument"], "Secret") || !strings.HasPrefix(out["last"], "error") {
			t.Errorf("%v", out)
		}
		if c == w.sarah && (!strings.HasPrefix(out["edit"], "error") || !strings.HasPrefix(out["withdraw"], "error")) {
			t.Errorf("changed another person's proposal: %v", out)
		}
		for _, name := range w.brain.Last().Tools {
			for _, bad := range []string{"approve", "review", "reject", "inbox", "deliver", "move"} {
				if strings.Contains(name, bad) {
					t.Errorf("tool %s", name)
				}
			}
		}
	}
	if w.up.Posts() != 0 {
		t.Error("something reached SpaceMan")
	}
	w.sarah.Want(404, "POST", "/api/v1/conversations", map[string]string{"space_id": "foreman", "text": "hi"}, nil)
}

// A request that was being answered when the server stopped is answered after
// the restart, without proposing twice.
func TestRestart(t *testing.T) {
	t.Parallel()
	w := setup(t)
	proposed := make(chan struct{})
	w.brain.Think(func(t *apptest.Turn) string {
		t.Propose("Export", "As ICS")
		close(proposed)
		<-t.Done()
		return ""
	})
	stop := w.StartJobs(t.Context())
	th := w.start(w.sarah, "please propose the export")
	<-proposed
	stop()
	w.Restart()
	again := ""
	w.brain.Think(func(t *apptest.Turn) string { again = t.Propose("Export of calendars", ""); return "Done." })
	w.Work()
	th = w.answered(w.sarah, th.ID, 1)
	if len(th.Tasks) != 1 || !strings.Contains(again, "ORB-1") || !strings.HasPrefix(again, "error") {
		t.Errorf("tasks %v, the second attempt got %q", th.Tasks, again)
	}
	if last := th.Messages[len(th.Messages)-1].Text; !strings.Contains(last, "ORB-1") {
		t.Errorf("answer: %s", last)
	}
}

func TestLimitsAndFailures(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.Work()
	w.brain.Fail(errors.New("boom"))
	th := w.answered(w.sarah, w.start(w.sarah, "what about ORB-9?").ID, 1)
	if th.Requests[0].State != "failed" || th.Requests[0].Error != "" || !strings.Contains(th.Messages[1].Text, "cannot answer right now") {
		t.Errorf("%+v", th)
	}
	w.assistant(map[string]any{"person_hourly_limit": 2})
	w.brain.Think(func(*apptest.Turn) string { return "ok" })
	w.answered(w.sarah, w.start(w.sarah, "two").ID, 1)
	n := len(w.brain.Turns())
	if th := w.answered(w.sarah, w.start(w.sarah, "three").ID, 1); !strings.Contains(th.Messages[1].Text, "asked a lot") || len(w.brain.Turns()) != n {
		t.Errorf("over the limit: %+v", th.Messages)
	}
	w.assistant(map[string]any{"enabled": false})
	if th := w.answered(w.admin, w.start(w.admin, "anybody?").ID, 1); !strings.Contains(th.Messages[1].Text, "turned off") {
		t.Errorf("turned off: %+v", th.Messages)
	}
}

func TestNotifications(t *testing.T) {
	t.Parallel()
	w := setup(t)
	var task board.Task
	w.sarah.Want(201, "POST", "/api/v1/spaces/orbit/tasks", map[string]any{"title": "Export", "description": "", "type": "feature", "priority": "normal"}, &task)
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/question", map[string]any{"revision": task.Revision, "version": task.Version, "comment": "Which format?"}, &task)
	var list struct{ Items []chat.Notification }
	w.sarah.Want(200, "GET", "/api/v1/notifications", nil, &list)
	if len(list.Items) != 1 || list.Items[0].Read || !strings.Contains(list.Items[0].Text, "Which format?") || list.Items[0].TaskKey != "ORB-1" {
		t.Errorf("%+v", list.Items)
	}
	w.sarah.Want(204, "POST", "/api/v1/notifications/read", nil, nil)
	w.sarah.Want(200, "GET", "/api/v1/notifications", nil, &list)
	if !list.Items[0].Read {
		t.Error("still unread")
	}
}

// The time of a status reply and the date the assistant is told follow the time
// zone of the general settings, UTC when none is set.
func TestTimeZone(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.Work()
	var task board.Task
	w.sarah.Want(201, "POST", "/api/v1/spaces/orbit/tasks", map[string]any{"title": "Export", "description": "", "type": "feature", "priority": "normal"}, &task)
	status := func() string {
		th := w.answered(w.sarah, w.start(w.sarah, "status ORB-1").ID, 1)
		return th.Messages[len(th.Messages)-1].Text
	}
	set := func(zone string) {
		w.admin.Put(200, "/api/v1/settings/general", map[string]any{"instance_name": "Home", "timezone": zone}, nil)
	}
	const layout = "2 January 2006, 15:04 MST"
	if got, want := status(), task.UpdatedAt.UTC().Format(layout); !strings.Contains(got, want) {
		t.Errorf("without a time zone: want %q in %q", want, got)
	}
	set("Asia/Tokyo")
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := status(), task.UpdatedAt.In(tokyo).Format(layout); !strings.HasSuffix(want, "JST") || !strings.Contains(got, want) {
		t.Errorf("in Tokyo: want %q in %q", want, got)
	}

	// One of these two has another date than UTC, whatever the hour is.
	zone := "Pacific/Pago_Pago"
	if time.Now().UTC().Hour() >= 11 {
		zone = "Pacific/Kiritimati"
	}
	there, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	set(zone)
	w.brain.Think(func(*apptest.Turn) string { return "Today." })
	today := func() string { return "Today is " + time.Now().In(there).Format("Monday, 2 January 2006") + "." }
	before := today()
	w.answered(w.sarah, w.start(w.sarah, "which day is it?").ID, 1)
	if sys := w.brain.Last().System; !strings.Contains(sys, before) && !strings.Contains(sys, today()) {
		t.Errorf("in %s: want %q in %s", zone, before, sys)
	}
}

func TestAskSpace(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.Work()
	w.brain.Think(func(t *apptest.Turn) string { return "See " + t.Propose("From a client", "") })
	token := w.sarah.Token("spaces:read", "tasks:read", "tasks:propose", "assistant:use")
	var a chat.AskAnswer
	w.WithToken(token).Want(http.StatusOK, "POST", "/api/v1/spaces/orbit/ask", map[string]string{"question": "propose something"}, &a)
	if a.State != "done" || !slices.Equal(a.Tasks, []string{"ORB-1"}) || !strings.HasPrefix(a.Answer, "See ORB-1") {
		t.Errorf("%+v", a)
	}
}

// The files of a conversation go with it, at once, but for what a task uses.
func TestDeletionTakesTheFiles(t *testing.T) {
	t.Parallel()
	w := setup(t)
	th := w.start(w.sarah, "look at this")
	save := func(name string) string {
		f, err := w.Files.Save(t.Context(), "sarah", name, -1, strings.NewReader(name))
		if err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	said, used, unused := save("said"), save("used"), save("unused")
	var task board.Task
	w.sarah.Want(201, "POST", "/api/v1/spaces/orbit/tasks", map[string]any{"title": "Export is broken", "description": "Nothing comes out.", "type": "bug", "priority": "high", "acceptance_criteria": []string{"It works"}}, &task)
	if err := w.Store.Tx(t.Context(), "test", func(tx *sqlitedb.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(t.Context(), `SELECT max(seq) FROM conversation_messages WHERE conversation_id = ?`, th.ID).Scan(&seq); err != nil {
			return err
		}
		return errors.Join(files.ToMessage(t.Context(), tx, seq, "sarah", []string{said, used}), files.ToTask(t.Context(), tx, task.ID, "sarah", []string{used}))
	}); err != nil {
		t.Fatal(err)
	}
	w.sarah.Want(204, "DELETE", "/api/v1/conversations/"+th.ID, nil, nil)
	if _, _, err := w.Files.Open(t.Context(), said, false); err == nil {
		t.Error("a file outlived its conversation")
	}
	for _, id := range []string{used, unused} {
		if _, _, err := w.Files.Open(t.Context(), id, false); err != nil {
			t.Error(err)
		}
	}
}

// A runtime that is not ready says in the chat why, and not the cause.
func TestNotReady(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.Work()
	w.brain.Fail(&chat.NotReady{Say: "I am still downloading.", Err: errors.New("dial tcp 10.0.0.9: refused")})
	th := w.answered(w.sarah, w.start(w.sarah, "hello?").ID, 1)
	if answer := th.Messages[len(th.Messages)-1].Text; !strings.Contains(answer, "I am still downloading.") || strings.Contains(answer, "10.0.0.9") {
		t.Errorf("answered %q", answer)
	}
}
