package chat_test

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

// teller is a platform that keeps what it is told to send.
type teller struct {
	mu   sync.Mutex
	sent []string
	to   []chat.Destination
	send func(ctx context.Context) (string, error) // nil: it works
}

func (p *teller) History(context.Context, chat.Incoming) (chat.History, error) {
	return chat.History{}, nil
}
func (p *teller) Working(context.Context, chat.Incoming) {}
func (p *teller) Send(ctx context.Context, to chat.Destination, text string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !strings.Contains(text, "What came of") {
		return "1", nil // the answer to the request
	}
	p.sent, p.to = append(p.sent, text), append(p.to, to)
	if p.send != nil {
		return p.send(ctx)
	}
	return "1", nil
}

func (p *teller) fail(send func(ctx context.Context) (string, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.send = send
}

func (p *teller) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.sent)
}

const internalText = "Fixed the export.\n\nThe key was sk-ant-abcdefgh12345678 on the build host."

// asked makes a task that Rita asked for in a chat, and brings it to a result.
func (w *world) asked(p chat.Platform, change func(*chat.Incoming)) (task board.Task) {
	w.t.Helper()
	w.Chat.Register(chat.Slack, p)
	w.admin.Want(201, "POST", "/api/v1/channels", map[string]any{"platform": "slack", "installation": "T1", "channel_id": "C1", "name": "#orbit-dev", "space_id": w.orbit.ID, "enabled": true,
		"allow_proposals": true, "allow_foreign": false, "reply_triggers": false, "notify": true, "inquiry_access": "board_only"}, nil)
	w.participants()
	in := chat.Incoming{Key: "1", Platform: chat.Slack, Installation: "T1", ChannelID: "C1", ThreadID: "1.1", Command: "task", Args: "Repair the export", Alone: true,
		Person: spaces.Person{Platform: chat.Slack, Installation: "T1", ExternalID: "U1", Name: "Rita"}, Message: chat.Message{ID: "1.1", AuthorName: "Rita", Text: "task Repair the export"},
		To: chat.Destination{Installation: "T1", ChannelID: "C1", ThreadID: "1.1", MentionID: "U1", MentionName: "Rita"}}
	if change != nil {
		change(&in)
	}
	if _, err := w.Chat.Accept(w.t.Context(), in); err != nil {
		w.t.Fatal(err)
	}
	apptest.Eventually(w.t, "the proposal", func() bool {
		var page struct{ Items []board.Task }
		w.admin.Want(200, "GET", "/api/v1/tasks?space=orbit", nil, &page)
		if len(page.Items) > 0 {
			task = page.Items[0]
		}
		return task.ID != ""
	})
	w.finished(task)
	return task
}

func (w *world) participants() {
	w.t.Helper()
	var sp map[string]any
	w.admin.Want(200, "GET", "/api/v1/spaces/orbit", nil, &sp)
	in := map[string]any{}
	for _, k := range []string{"upstream_id", "slug", "name", "task_prefix", "enabled", "allow_proposals", "inquiry_access", "knowledge", "notifications"} {
		in[k] = sp[k]
	}
	in["participation"] = "channel_participants"
	w.admin.Put(200, "/api/v1/spaces/"+w.orbit.ID, in, nil)
}

// finished approves a task and lets SpaceMan finish it with internalText.
func (w *world) finished(task board.Task) {
	w.t.Helper()
	w.admin.Want(200, "POST", "/api/v1/tasks/"+task.ID+"/approval", map[string]any{"revision": task.Revision, "version": task.Version, "priority": "normal"}, nil)
	apptest.Eventually(w.t, "the delivery", func() bool { w.Board.Wake(); return w.detail(w.admin, task.ID).State == "in_spaceman" })
	c := w.detail(w.admin, task.ID).Submitted.CorrelationID
	w.up.Triage(c, "done", "", "done")
	w.up.Result(c, internalText)
	if err := w.Board.Follow(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) detail(c *apptest.Client, id string) (d board.Detail) {
	w.t.Helper()
	c.Want(200, "GET", "/api/v1/tasks/"+id, nil, &d)
	return d
}

// place is what the release dialog shows.
func (w *world) place(task board.Task) (p board.Place) {
	w.t.Helper()
	w.admin.Want(200, "GET", "/api/v1/tasks/"+task.ID+"/releases", nil, &p)
	return p
}

// release releases to the place that is shown now.
func (w *world) release(status int, task board.Task, text string, after int) {
	w.t.Helper()
	w.releaseTo(status, task, text, after, w.place(task).ID)
}

func (w *world) releaseTo(status int, task board.Task, text string, after int, place string) {
	w.t.Helper()
	w.admin.Want(status, "POST", "/api/v1/tasks/"+task.ID+"/releases", map[string]any{"text": text, "after": after, "place": place}, nil)
}

func (w *world) state(task board.Task, want string) board.Release {
	w.t.Helper()
	var last board.Release
	apptest.Eventually(w.t, "the release is "+want, func() bool {
		list := w.detail(w.admin, task.ID).Releases
		last = list[len(list)-1]
		return last.State == want
	})
	return last
}

func body(t *testing.T, c *apptest.Client, method, path string, in any) (int, string) {
	t.Helper()
	res := c.Do(t.Context(), method, "/api/v1"+path, in, nil)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}

// Until a reviewer releases it, nobody else gets at a result.
func TestResultIsForReviewers(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.Work()
	var task board.Task
	w.brain.Think(func(b *apptest.Turn) string {
		return b.Call("create_task_proposal", map[string]any{"title": "Repair the export", "description": "It is broken.", "type": "bug", "priority": "normal", "labels": []string{}, "acceptance_criteria": []string{}})
	})
	th := w.answered(w.sarah, w.start(w.sarah, "please repair it").ID, 1)
	w.admin.Want(200, "GET", "/api/v1/tasks/"+th.Tasks[0], nil, &task)
	w.release(409, task, "Nothing yet", 0)
	w.finished(task)

	r := w.detail(w.admin, task.ID).Result
	if r == nil || !strings.HasPrefix(r.Text, "Fixed the export.") || strings.Contains(r.Text, "sk-ant") || !strings.Contains(r.Text, "[removed]") || !r.SecretsRemoved {
		t.Fatalf("the reviewer sees %+v", r)
	}
	var stored string
	if err := w.Store.Read().QueryRow(`SELECT body FROM task_results`).Scan(&stored); err != nil || strings.Contains(stored, "sk-ant") {
		t.Errorf("stored %q, %v", stored, err)
	}
	adminToken := w.WithToken(w.admin.Token("*:*"))
	others := map[string]*apptest.Client{"requester": w.sarah, "her token": w.WithToken(w.sarah.Token("tasks:read")), "an administrator's token": adminToken}
	hidden := func(step string) {
		t.Helper()
		for who, c := range others {
			for _, path := range []string{"", "/status", "/comments"} {
				if _, b := body(t, c, "GET", "/tasks/"+task.ID+path, nil); strings.Contains(b, "build host") || strings.Contains(b, "Fixed the export") {
					t.Errorf("%s: %s reads the result at %q: %s", step, who, path, b)
				}
			}
			if _, b := body(t, c, "GET", "/tasks?q=build+host", nil); strings.Contains(b, task.Key) {
				t.Errorf("%s: %s finds it by the result", step, who)
			}
		}
		if _, b := body(t, w.admin, "GET", "/audit-events?target_id="+task.ID, nil); strings.Contains(b, "build host") || strings.Contains(b, "For you") {
			t.Errorf("%s: the audit log has the text", step)
		}
	}
	hidden("unreleased")
	// The assistant, also when the reviewer asks it.
	w.brain.Think(func(b *apptest.Turn) string {
		return b.Call("get_task", map[string]any{"key": task.Key}) + b.Call("get_task_status", map[string]any{"key": task.Key})
	})
	for _, c := range []*apptest.Client{w.sarah, w.admin} {
		id := w.start(c, "what came of it?").ID
		ans := w.answered(c, id, 1)
		if last := ans.Messages[len(ans.Messages)-1].Text; strings.Contains(last, "build host") || !strings.Contains(last, task.Key) {
			t.Errorf("the assistant says %s", last)
		}
	}
	for who, c := range others {
		for path, in := range map[string]any{"/releases": map[string]any{"text": "x", "after": 0, "place": ""}, "/releases/rel_x": map[string]any{"action": "post_again"}} {
			if status, b := body(t, c, "POST", "/tasks/"+task.ID+path, in); status != 403 {
				t.Errorf("%s releases at %s: %d %s", who, path, status, b)
			}
		}
		if status, _ := body(t, c, "GET", "/tasks/"+task.ID+"/releases", nil); status != 403 {
			t.Errorf("%s asks where it goes: %d", who, status)
		}
	}

	w.release(422, task, "", 0)
	w.release(422, task, strings.Repeat("a", 10_001), 0)
	w.release(200, task, "For you: the export works. ghp_abcdefghijklmnopqrstuvwxyz", 0)
	w.release(409, task, "For you: the export works.", 0) // the same click again
	w.release(409, task, "x", 5)
	hidden("released")
	d := w.detail(w.sarah, task.ID)
	if len(d.Releases) != 1 || d.Releases[0].Text != "For you: the export works. [removed]" || d.Releases[0].State != "" || d.Result != nil {
		t.Errorf("the requester reads %+v", d.Releases)
	}
	if r := w.state(task, "posted"); r.Reason != "" {
		t.Errorf("released %+v", r)
	}
	w.sarah.Want(200, "GET", "/api/v1/conversations/"+th.ID, nil, &th)
	notices := slices.DeleteFunc(th.Messages, func(m chat.Shown) bool { return m.Role != "notice" })
	if len(notices) != 1 || !strings.Contains(notices[0].Text, "What came of ["+task.Key+"]") || !strings.Contains(notices[0].Text, "the export works. [removed]") {
		t.Errorf("the conversation has %+v", notices)
	}
	var bell struct{ Items []chat.Notification }
	w.sarah.Want(200, "GET", "/api/v1/notifications", nil, &bell)
	if bell.Items[0].Kind != "released" || strings.Contains(bell.Items[0].Text, "works") {
		t.Errorf("notified %+v", bell.Items[0])
	}
}

func TestReleaseIsPostedOnce(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := &teller{}
	w.Work()
	task := w.asked(p, nil)
	var place board.Place
	w.admin.Want(200, "GET", "/api/v1/tasks/"+task.ID+"/releases", nil, &place)
	if place.Reason != "" || place.Where != "The thread in #orbit-dev in Slack. Everybody there can read it." {
		t.Errorf("it goes to %+v", place)
	}
	// Two clicks, and two reviewers, at once.
	var wg sync.WaitGroup
	results := make([]int, 6)
	for i := range results {
		wg.Go(func() {
			res := w.admin.Do(t.Context(), "POST", "/api/v1/tasks/"+task.ID+"/releases", map[string]any{"text": "It works.", "after": 0, "place": place.ID}, nil)
			_ = res.Body.Close()
			results[i] = res.StatusCode
		})
	}
	wg.Wait()
	slices.Sort(results)
	if !slices.Equal(results, []int{200, 409, 409, 409, 409, 409}) {
		t.Errorf("answered %v", results)
	}
	w.state(task, "posted")
	if p.count() != 1 || p.to[0].ChannelID != "C1" || p.to[0].ThreadID != "1.1" || !strings.HasSuffix(p.sent[0], "It works.") {
		t.Fatalf("sent %q to %+v", p.sent, p.to)
	}
	// It certainly was not sent: SpaceMate tries again.
	tries := 0
	p.fail(func(context.Context) (string, error) {
		if tries++; tries == 1 {
			return "", chat.RetryError{Err: errors.New("busy")}
		}
		if tries == 2 {
			return "", &net.OpError{Op: "dial", Err: errors.New("refused")}
		}
		return "1", nil
	})
	w.release(200, task, "More.", 1)
	w.state(task, "waiting")
	w.exec(`UPDATE outgoing_messages SET next_attempt_at = 0`)
	apptest.Eventually(t, "the third try", func() bool {
		w.exec(`UPDATE outgoing_messages SET next_attempt_at = 0`)
		w.release(409, task, "wake", 0)
		return p.count() == 4
	})
	w.state(task, "posted")
}

func (w *world) exec(query string) {
	w.t.Helper()
	if _, err := w.Store.Write().ExecContext(w.t.Context(), query); err != nil {
		w.t.Fatal(err)
	}
}

func TestReleaseThatMayBePosted(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := &teller{}
	w.Work()
	task := w.asked(p, nil)
	resolve := func(status int, id, action string) {
		t.Helper()
		w.admin.Want(status, "POST", "/api/v1/tasks/"+task.ID+"/releases/"+id, map[string]string{"action": action, "place": w.place(task).ID}, nil)
	}
	for i, c := range []struct {
		name, state string
		external    string
		err         error
	}{
		{"the answer was lost", "unclear", "", errors.New("connection reset")},
		{"a part was posted", "unclear", "7", chat.RetryError{Err: errors.New("slow down")}},
		{"a part was posted, the rest refused", "unclear", "7", chat.PermanentError{Err: errors.New("no")}},
		{"it was refused", "failed", "", chat.PermanentError{Err: errors.New("is_archived")}},
	} {
		p.fail(func(context.Context) (string, error) { return c.external, c.err })
		before := p.count()
		w.release(200, task, c.name, i)
		r := w.state(task, c.state)
		if r.Reason == "" || p.count() != before+1 {
			t.Errorf("%s: %+v after %d tries", c.name, r, p.count()-before)
		}
		p.fail(nil)
		if c.state == "failed" {
			resolve(409, r.ID, "posted")
		}
		if i == 0 {
			resolve(200, r.ID, "posted")
			resolve(409, r.ID, "post_again")
			w.state(task, "posted")
			continue
		}
		resolve(200, r.ID, "post_again")
		resolve(409, r.ID, "post_again")
		w.state(task, "posted")
		if p.count() != before+2 {
			t.Errorf("%s: posted %d times", c.name, p.count()-before)
		}
	}

	// The server stops while it posts.
	reached, stopped := make(chan struct{}), 0
	p.fail(func(ctx context.Context) (string, error) {
		if stopped++; stopped == 1 {
			close(reached)
		}
		<-ctx.Done()
		return "", ctx.Err()
	})
	before := p.count()
	w.release(200, task, "At the wrong time.", 4)
	<-reached
	w.Restart()
	w.admin = w.Admin()
	p.fail(nil)
	w.Chat.Register(chat.Slack, p)
	w.Work()
	r := w.state(task, "unclear")
	if p.count() != before+1 || !strings.Contains(r.Reason, "stopped") {
		t.Errorf("after the restart: %+v, tried %d times", r, p.count()-before)
	}
}

// Every reason why a release is only on the task, as the reviewer reads it
// before and after.
func TestReleaseWithoutPlace(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, why string
		change    string
	}{
		{"channel of another space", "does not belong to this space", `UPDATE chat_bindings SET space_id = (SELECT id FROM spaces WHERE slug = 'foreman')`},
		{"channel removed", "does not belong to this space", `DELETE FROM chat_bindings`},
		{"channel off", "is turned off", `UPDATE chat_bindings SET enabled = 0`},
		{"notifications off", "does not want notifications", `UPDATE chat_bindings SET notify = 0`},
		{"conversation deleted", "was deleted", `DELETE FROM conversations`},
		{"private, may not see the task", "may not see this task", `UPDATE conversations SET private = 1; UPDATE invocations SET request = json_set(request, '$.private', json('true')); UPDATE spaces SET enabled = 0 WHERE slug = 'orbit'`},
		{"moved", "moved here from another space", `UPDATE tasks SET conversation_id = NULL; UPDATE task_reviews SET decision = 'moved'`},
		{"not from a chat", "not asked for in a chat", `UPDATE tasks SET conversation_id = NULL`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := setup(t)
			p := &teller{}
			w.Work()
			task := w.asked(p, nil)
			for _, q := range strings.Split(c.change, "; ") {
				w.exec(q)
			}
			if strings.Contains(c.change, "enabled = 0 WHERE slug") {
				// Nobody can review in a space that is off, so ask directly.
				got, err := w.Chat.Place(t.Context(), w.Store.Read(), w.task(task.ID))
				if err != nil || !strings.Contains(got.Reason, c.why) {
					t.Errorf("the reason is %+v, %v", got, err)
				}
				return
			}
			var place board.Place
			w.admin.Want(200, "GET", "/api/v1/tasks/"+task.ID+"/releases", nil, &place)
			if !strings.Contains(place.Reason, c.why) || place.Where != "" {
				t.Errorf("before: %+v", place)
			}
			w.release(200, task, "It works.", 0)
			if r := w.state(task, "not_posted"); r.Reason != place.Reason || p.count() != 0 {
				t.Errorf("after: %+v, sent %d", r, p.count())
			}
		})
	}
	t.Run("slash command", func(t *testing.T) {
		t.Parallel()
		w := setup(t)
		p := &teller{}
		w.Work()
		task := w.asked(p, func(in *chat.Incoming) { in.To.Ephemeral, in.To.ThreadID = true, "" })
		w.release(200, task, "It works.", 0)
		w.state(task, "posted")
		if p.count() != 1 || !p.to[0].Private || p.to[0].ChannelID != "U1" {
			t.Errorf("sent to %+v", p.to)
		}
	})
}

// A release that waits is posted only where the reviewer saw that it goes, and
// only while that is still allowed.
func TestReleaseThatWaits(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, why     string
		before, after string
	}{
		{"channel of another space", "does not belong to this space", "", `UPDATE chat_bindings SET space_id = (SELECT id FROM spaces WHERE slug = 'foreman')`},
		{"channel removed", "does not belong to this space", "", `DELETE FROM chat_bindings`},
		{"channel off", "is turned off", "", `UPDATE chat_bindings SET enabled = 0`},
		{"notifications off", "does not want notifications", "", `UPDATE chat_bindings SET notify = 0`},
		{"private, may not see the task", "may not see this task", `UPDATE conversations SET private = 1; UPDATE invocations SET request = json_set(request, '$.private', json('true'))`, `UPDATE spaces SET enabled = 0 WHERE slug = 'orbit'`},
		{"somewhere else now", "has changed", "", `UPDATE invocations SET request = json_set(request, '$.to.thread_id', '9.9')`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := setup(t)
			p := &teller{}
			w.Work()
			task := w.asked(p, nil)
			run := func(queries string) {
				for q := range strings.SplitSeq(queries, "; ") {
					w.exec(q)
				}
			}
			if c.before != "" {
				run(c.before)
			}
			p.fail(func(context.Context) (string, error) { return "", chat.RetryError{Err: errors.New("busy")} })
			w.release(200, task, "It works.", 0)
			apptest.Eventually(t, "the first try", func() bool { return p.count() == 1 })
			w.state(task, "waiting")
			run(c.after)
			p.fail(nil)
			// Read from the database: in a space that is off nobody can look.
			var state, reason string
			apptest.Eventually(t, "the release is not posted", func() bool {
				if err := w.Store.Read().QueryRow(`SELECT state, reason FROM task_releases`).Scan(&state, &reason); err != nil {
					t.Fatal(err)
				}
				return state != "waiting"
			})
			if state != "not_posted" || !strings.Contains(reason, c.why) || p.count() != 1 {
				t.Errorf("%s, %q, after %d tries", state, reason, p.count())
			}
		})
	}
}

// What the dialog showed is what happens: when the place changes while it is
// open, the reviewer is shown the new one first.
func TestReleaseToTheShownPlace(t *testing.T) {
	t.Parallel()
	w := setup(t)
	p := &teller{}
	w.Work()
	task := w.asked(p, nil)
	channel := w.place(task)
	w.exec(`UPDATE chat_bindings SET notify = 0`)
	nowhere := w.place(task)
	if channel.ID == "" || nowhere.ID != "" {
		t.Fatalf("the places are %+v and %+v", channel, nowhere)
	}
	refused := func(path string, in map[string]any, says string) {
		t.Helper()
		if status, b := body(t, w.admin, "POST", "/tasks/"+task.ID+path, in); status != 409 || !strings.Contains(b, says) {
			t.Errorf("%s: %d %s", path, status, b)
		}
	}
	// Shown a channel, there is none any more.
	refused("/releases", map[string]any{"text": "It works.", "after": 0, "place": channel.ID}, "Now: Nowhere.")
	// Shown nowhere, it would be posted now.
	w.exec(`UPDATE chat_bindings SET notify = 1`)
	refused("/releases", map[string]any{"text": "It works.", "after": 0, "place": ""}, "#orbit-dev")
	if n := len(w.detail(w.admin, task.ID).Releases); n != 0 || p.count() != 0 {
		t.Fatalf("%d releases, %d posted", n, p.count())
	}

	w.exec(`UPDATE chat_bindings SET notify = 0`)
	w.releaseTo(200, task, "It works.", 0, "")
	r := w.state(task, "not_posted")
	if !r.CanPost {
		t.Error("it can be tried again")
	}
	w.exec(`UPDATE chat_bindings SET notify = 1`)
	// "Try again" from a page that showed something else.
	refused("/releases/"+r.ID, map[string]any{"action": "post_again", "place": ""}, "#orbit-dev")
	refused("/releases/"+r.ID, map[string]any{"action": "post_again"}, "#orbit-dev")
	if p.count() != 0 {
		t.Fatal("it was posted")
	}
	w.admin.Want(200, "POST", "/api/v1/tasks/"+task.ID+"/releases/"+r.ID, map[string]any{"action": "post_again", "place": channel.ID}, nil)
	w.state(task, "posted")
	if p.count() != 1 {
		t.Errorf("posted %d times", p.count())
	}
	w.exec(`UPDATE tasks SET conversation_id = NULL`)
	if w.detail(w.admin, task.ID).Releases[0].CanPost {
		t.Error("without a conversation nothing can be tried again")
	}
}

func (w *world) task(id string) board.Task {
	w.t.Helper()
	t, err := w.Board.Find(w.t.Context(), w.Store.Read(), id)
	if err != nil {
		w.t.Fatal(err)
	}
	return t
}
