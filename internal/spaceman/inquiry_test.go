package spaceman_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

const askSpace = "spc_01m9d27ymwed59kcc8p0yftccw"

func standIn(t *testing.T) (*spacemantest.Fake, *spaceman.Client, string) {
	f := spacemantest.New(spacemantest.Space{ID: askSpace, Slug: "orbit", Name: "Orbit", State: "active"})
	url := f.Serve(t)
	return f, spaceman.New(url, spacemantest.AskToken), url
}

func ask(t *testing.T, c *spaceman.Client, key string) (spaceman.Inquiry, error) {
	return c.Ask(t.Context(), askSpace, key, spaceman.NewInquiry{Question: "Why?", Level: "documentation"})
}

func TestInquiryStates(t *testing.T) {
	f, c, _ := standIn(t)
	read := func(id string) spaceman.Inquiry {
		t.Helper()
		q, err := c.Inquiry(t.Context(), askSpace, id)
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	source := spacemantest.Evidence{Kind: "file", Reference: "app/README.md:1-4", Revision: "abc"}
	for name, tc := range map[string]struct {
		do          func(id string)
		state, why  string
		answer      string
		unfinished  bool
		noExpiresAt bool
	}{
		"queued":      {do: func(string) {}, state: "queued", unfinished: true},
		"running":     {do: f.Start, state: "running", unfinished: true},
		"held":        {do: func(id string) { f.Hold(id, "secret for now") }, state: "awaiting_review", unfinished: true},
		"answered":    {do: func(id string) { f.Answer(id, "Because.", source) }, state: "answered", answer: "Because."},
		"released":    {do: func(id string) { f.Hold(id, "Checked.", source); f.Release(id) }, state: "answered", answer: "Checked."},
		"denied":      {do: func(id string) { f.Hold(id, "No."); f.Deny(id) }, state: "declined", why: "not_released"},
		"declined":    {do: func(id string) { f.Decline(id, "out_of_scope") }, state: "declined", why: "out_of_scope"},
		"failed":      {do: func(id string) { f.Fail(id, "run_failed") }, state: "failed", why: "run_failed"},
		"review full": {do: func(id string) { f.Fail(id, "review_full") }, state: "failed", why: "review_full", noExpiresAt: true},
		"expired":     {do: f.Expire, state: "expired"},
		"withdrawn":   {do: f.Withdraw, state: "cancelled"},
		"final":       {do: func(id string) { f.Expire(id); f.Answer(id, "Late.") }, state: "expired"},
	} {
		made, err := ask(t, c, name)
		if err != nil {
			t.Fatal(err)
		}
		tc.do(made.ID)
		q := read(made.ID)
		if q.State != tc.state || q.DeclineReason+q.FailureCode != tc.why || q.Answer != tc.answer ||
			q.FinishedAt.IsZero() != tc.unfinished || q.ExpiresAt.IsZero() != tc.noExpiresAt || (tc.answer != "") != (len(q.Evidence) == 1) {
			t.Errorf("%s: %+v", name, q)
		}
		if tc.state == "awaiting_review" && q.ExpiresAt.Before(time.Now().Add(71*time.Hour)) {
			t.Errorf("a held answer expires at %v", q.ExpiresAt)
		}
	}
}

func TestInquiryRefusals(t *testing.T) {
	f, c, url := standIn(t)
	refused := func(err error, status int, code string) *spaceman.Error {
		t.Helper()
		var e *spaceman.Error
		if !errors.As(err, &e) || e.Status != status || e.Code != code {
			t.Fatalf("got %v, want %d %s", err, status, code)
		}
		return e
	}
	first, err := ask(t, c, "first")
	if err != nil {
		t.Fatal(err)
	}
	// Another token, also one that replaces this one, sees nothing of it and has
	// keys of its own.
	other := spaceman.New(url, spacemantest.AskToken+"2")
	_, err = other.Inquiry(t.Context(), askSpace, first.ID)
	refused(err, 404, "not_found")
	_, err = other.CancelInquiry(t.Context(), askSpace, first.ID)
	refused(err, 404, "not_found")
	if q, err := ask(t, other, "first"); err != nil || q.ID == first.ID {
		t.Errorf("the key of another token: %+v, %v", q, err)
	}

	f.InquiryLevel(askSpace, "project_summary")
	if q, err := ask(t, c, "narrow"); err != nil || q.AskedLevel != "documentation" || q.EffectiveLevel != "project_summary" {
		t.Errorf("a space with a lower level: %+v, %v", q, err)
	}

	f.Busy(90 * time.Second)
	_, err = ask(t, c, "busy")
	if e := refused(err, 429, "rate_limited"); e.RetryAfter != 90*time.Second {
		t.Errorf("retry after %v", e.RetryAfter)
	}
	f.Busy(0)

	f.InquiriesOff(askSpace, true)
	_, err = ask(t, c, "off")
	refused(err, 409, "inquiries_disabled")
	if q, err := c.Inquiry(t.Context(), askSpace, first.ID); err != nil || q.State != "failed" || q.FailureCode != "withdrawn" {
		t.Errorf("an open one when inquiries go off: %+v, %v", q, err)
	}
	// What was asked is still found, and the refused key is not used up.
	f.Forget()
	if q, err := ask(t, c, "first"); err != nil || q.ID != first.ID {
		t.Errorf("a key is kept for good: %+v, %v", q, err)
	}
	f.InquiriesOff(askSpace, false)
	if _, err := ask(t, c, "off"); err != nil {
		t.Errorf("the refused key: %v", err)
	}

	f.GrantAsk(false)
	_, err = ask(t, c, "denied")
	refused(err, 404, "not_found")
}

func TestInquiryFaults(t *testing.T) {
	f, c, _ := standIn(t)
	broken := func(when bool) {
		f.AskFault(func(w http.ResponseWriter, _ *http.Request, before bool) bool {
			if before == when {
				w.WriteHeader(http.StatusBadGateway)
				return true
			}
			return false
		})
	}
	for key, before := range map[string]bool{"before": true, "after": false} {
		n := len(f.Inquiries())
		broken(before)
		if _, err := ask(t, c, key); spaceman.Status(err) != 502 {
			t.Fatalf("%s: %v", key, err)
		}
		if stored := len(f.Inquiries()) - n; (stored == 0) != before {
			t.Errorf("%s storing: %d stored", key, stored)
		}
		f.AskFault(nil)
		if _, err := ask(t, c, key); err != nil || len(f.Inquiries()) != n+1 {
			t.Errorf("%s, asked again: %d, %v", key, len(f.Inquiries())-n, err)
		}
	}

	// A question that arrived and was not answered in time may be there.
	f.AskFault(func(_ http.ResponseWriter, r *http.Request, before bool) bool {
		if !before {
			<-r.Context().Done()
		}
		return !before
	})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, err := c.Ask(ctx, askSpace, "slow", spaceman.NewInquiry{Question: "Why?", Level: "documentation"})
	if err == nil || spaceman.NotSent(err) || spaceman.Why(err) != "timed out" {
		t.Errorf("a timeout after sending: %v (not sent: %v)", err, spaceman.NotSent(err))
	}
	if n := len(f.Inquiries()); n != 3 {
		t.Errorf("%d stored", n)
	}
}
