package chat_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

// token issues an API token of an account that may use the assistant, for one
// space at a level.
func (w *asker) token(c *apptest.Client, space, level string) *apptest.Client {
	w.t.Helper()
	var issued struct{ Token, ID string }
	c.Want(201, "POST", "/api/v1/auth/tokens", map[string]any{"name": "ci " + space + level, "permissions": []map[string]string{{"object": "assistant", "action": "use"}, {"object": "spaces", "action": "read"}, {"object": "tasks", "action": "read"}}}, &issued)
	c.Want(204, "PUT", "/api/v1/clients/"+issued.ID+"/policy", map[string]any{"token_id": issued.ID, "space_ids": []string{space}, "inquiry_access": level, "requests_per_hour": 0}, nil)
	return w.WithToken(issued.Token)
}

func (w *asker) read(c *apptest.Client, id string) (q chat.SpaceQuestion) {
	w.t.Helper()
	c.Want(200, "GET", "/api/v1/spaces/"+w.orbit.ID+"/questions/"+id, nil, &q)
	return q
}

// A client asks, hears at once that the space was asked, and reads the answer
// later. Nobody else reads it, and no token beyond its own reach.
func TestReadingAQuestion(t *testing.T) {
	t.Parallel()
	w := asking(t)
	w.Work()
	client := w.token(w.sarah, w.orbit.ID, "technical_read_only")
	var out chat.AskAnswer
	client.Want(200, "POST", "/api/v1/spaces/"+w.orbit.ID+"/ask", map[string]string{"question": "how long?"}, &out)
	if out.Question == nil || out.Question.State != "waiting" {
		t.Fatalf("asked: %+v", out)
	}
	id := out.Question.ID
	if q := w.read(client, id); q.State != "waiting" || q.Question != question || q.Answer != "" || q.Held || q.AskedAt == nil {
		t.Errorf("while it waits: %+v", q)
	}
	var th chat.Thread
	w.sarah.Want(200, "GET", "/api/v1/conversations/"+out.ConversationID, nil, &th)
	if th.Question == nil || th.Question.ID != id || th.Question.Question != question {
		t.Errorf("the conversation waits for %+v", th.Question)
	}

	w.up.Hold(w.up.Inquiries()[0].ID, "A week.")
	w.follow()
	if q := w.read(client, id); !q.Held {
		t.Errorf("held: %+v", q)
	}
	w.up.Release(w.up.Inquiries()[0].ID)
	w.follow()
	if q := w.read(client, id); q.State != "ended" || q.Outcome != "answered" || !strings.Contains(q.Answer, "> A week.") || q.Message != "" {
		t.Errorf("answered: %+v", q)
	}
	th = chat.Thread{}
	w.sarah.Want(200, "GET", "/api/v1/conversations/"+out.ConversationID, nil, &th)
	if m := th.Messages[len(th.Messages)-1]; th.Question != nil || m.From != chat.ProjectSpace || th.Messages[0].From != "" {
		t.Errorf("after the answer: %+v, %+v", th.Question, th.Messages)
	}

	path := "/api/v1/spaces/" + w.orbit.ID + "/questions/" + id
	w.admin.Want(http.StatusNotFound, "GET", path, nil, nil) // another account
	w.token(w.sarah, w.orbit.ID, "board_only").Want(http.StatusNotFound, "GET", path, nil, nil)
	w.token(w.sarah, w.orbit.ID, "project_summary").Want(http.StatusNotFound, "GET", path, nil, nil) // asked at documentation
	w.read(w.token(w.sarah, w.orbit.ID, "documentation"), id)
	w.sarah.Want(http.StatusNotFound, "GET", "/api/v1/spaces/"+w.foreman.ID+"/questions/"+id, nil, nil)
	w.token(w.sarah, w.foreman.ID, "technical_read_only").Want(http.StatusNotFound, "GET", path, nil, nil) // a token for another space
	// Who is not a member any more does not read it either.
	w.exec(`DELETE FROM space_members`)
	client.Want(http.StatusNotFound, "GET", path, nil, nil)
}

// The check of the token asks nothing and tells what it can.
func TestAskingStatus(t *testing.T) {
	t.Parallel()
	w := asking(t)
	w.Work()
	status := func() (s chat.AskingStatus) {
		t.Helper()
		w.admin.Want(200, "GET", "/api/v1/spaceman/asking", nil, &s)
		return s
	}
	orbit := func(s chat.AskingStatus) chat.AskingSpace {
		t.Helper()
		for _, x := range s.Spaces {
			if x.ID == w.orbit.ID {
				return x
			}
		}
		t.Fatalf("no orbit in %+v", s)
		return chat.AskingSpace{}
	}
	s := status()
	if x := orbit(s); !s.Configured || s.Open != 0 || len(s.Spaces) != 2 || x.Check != "may" || x.Last != "" || len(w.up.Inquiries()) != 0 {
		t.Errorf("at first: %+v, %d questions", s, len(w.up.Inquiries()))
	}
	w.sarah.Want(http.StatusForbidden, "GET", "/api/v1/spaceman/asking", nil, nil)

	w.ask(w.sarah)
	if s := status(); s.Open != 1 || orbit(s).Last != "asked, no answer yet" {
		t.Errorf("while one waits: %+v", s)
	}
	w.up.Answer(w.up.Inquiries()[0].ID, "A week.")
	w.follow()
	if x := orbit(status()); x.Last != "answered" || x.LastAt == nil {
		t.Errorf("after an answer: %+v", x)
	}
	w.up.InquiriesOff(orbitUp, true)
	w.exec(`UPDATE space_questions SET ended_at = ended_at - 60000`)
	w.ask(w.sarah)
	if x := orbit(status()); x.Last != "inquiries are off in SpaceMan" || x.Check != "may" {
		t.Errorf("off: %+v", x)
	}

	w.up.GrantAsk(false)
	if x := orbit(status()); x.Check != "not_allowed" || !strings.Contains(x.Note, "Check the space ID") {
		t.Errorf("without the permission: %+v", x)
	}
	w.spaceman(map[string]any{"inquiry_token": "spaceman_at_revoked"})
	for _, x := range status().Spaces {
		if x.Check != "refused" {
			t.Errorf("a token SpaceMan does not know: %+v", x)
		}
	}
	w.spaceman(map[string]any{"clear_inquiry_token": true})
	if s := status(); s.Configured || len(s.Spaces) != 0 {
		t.Errorf("without a token: %+v", s)
	}
}

// A SpaceMan that answers nothing is waited for once, not once for each space.
func TestAskingStatusWithAHangingSpaceMan(t *testing.T) {
	t.Parallel()
	w := asking(t)
	var calls atomic.Int32
	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// The server sees that the caller left only after the body.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	t.Cleanup(hanging.Close)
	w.spaceman(map[string]any{"url": hanging.URL, "inquiry_token": spacemantest.AskToken})
	var s chat.AskingStatus
	w.admin.Want(200, "GET", "/api/v1/spaceman/asking", nil, &s)
	if calls.Load() != 1 || len(s.Spaces) != 2 {
		t.Fatalf("%d calls: %+v", calls.Load(), s)
	}
	for _, x := range s.Spaces {
		if x.Check != "failed" || x.Note == "" || x.Note != s.Spaces[0].Note {
			t.Errorf("%+v", x)
		}
	}
}
