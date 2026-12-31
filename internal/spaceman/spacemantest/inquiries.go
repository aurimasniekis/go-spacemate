package spacemantest

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Inquiry is a question it holds. Question, Context, Level and Key are what was
// sent; SpaceMan answers without them.
type Inquiry struct {
	ID             string     `json:"id"`
	SpaceID        string     `json:"space_id"`
	State          string     `json:"state"`
	AskedLevel     string     `json:"asked_level"`
	EffectiveLevel string     `json:"effective_level"`
	CorrelationID  string     `json:"correlation_id"`
	CreatedAt      time.Time  `json:"created_at"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	Answer         string     `json:"answer,omitempty"`
	Evidence       []Evidence `json:"evidence,omitempty"`
	DeclineReason  string     `json:"decline_reason,omitempty"`
	FailureCode    string     `json:"failure_code,omitempty"`

	Question string `json:"-"`
	Context  string `json:"-"`
	Key      string `json:"-"`
	token    string
	// The answer while a person looks at it.
	held         string
	heldEvidence []Evidence
}

// Evidence is what an answer cites.
type Evidence struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
	Revision  string `json:"revision"`
}

type question struct {
	Question      string `json:"question"`
	Context       string `json:"context"`
	CorrelationID string `json:"correlation_id"`
	Level         string `json:"level"`
}

type inquiries struct {
	list []*Inquiry
	// keys are by space, token and key, and are kept for good.
	keys  map[[3]string]*Inquiry
	asks  int
	off   map[string]bool
	max   map[string]string
	busy  time.Duration
	deny  bool
	fault func(w http.ResponseWriter, r *http.Request, before bool) bool
}

func newInquiries() inquiries {
	return inquiries{keys: map[[3]string]*Inquiry{}, off: map[string]bool{}, max: map[string]string{}}
}

// The defaults of SpaceMan: how long an inquiry may take, and a review.
const (
	openFor   = time.Hour
	reviewFor = 72 * time.Hour
)

var levels = map[string]int{"project_summary": 1, "documentation": 2, "technical_read_only": 3}

func (q *Inquiry) open() bool {
	return q.State == "queued" || q.State == "running" || q.State == "awaiting_review"
}

// Inquiries returns the questions that are there, oldest first.
func (f *Fake) Inquiries() []Inquiry {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Inquiry{}
	for _, q := range f.inquiries.list {
		out = append(out, *q)
	}
	return out
}

// Asks is how many times a question was sent by a token that may ask.
func (f *Fake) Asks() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inquiries.asks
}

// AskFault makes questions go wrong, as Fault does for items: before says that
// nothing is stored yet. nil: they work again. The stand-in is locked while the
// fault runs, so one that waits holds up every other request.
func (f *Fake) AskFault(fault func(w http.ResponseWriter, r *http.Request, before bool) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inquiries.fault = fault
}

// GrantAsk gives the asking token its permissions, or takes them.
func (f *Fake) GrantAsk(may bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inquiries.deny = !may
}

// InquiriesOff turns the inquiries of a space off or on. Turning them off ends
// the unfinished ones.
func (f *Fake) InquiriesOff(space string, off bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inquiries.off[space] = off
	for _, q := range f.inquiries.list {
		if off && q.SpaceID == space && q.open() {
			q.end("failed")
			q.FailureCode = "withdrawn"
		}
	}
}

// InquiryLevel sets the highest level of a space; without it every level goes.
func (f *Fake) InquiryLevel(space, level string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inquiries.max[space] = level
}

// Busy refuses new questions with 429 and Retry-After, as a reached limit does;
// 0 takes them again.
func (f *Fake) Busy(retryAfter time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inquiries.busy = retryAfter
}

// change does something to an unfinished inquiry. One that has ended never
// changes.
func (f *Fake) change(id string, do func(q *Inquiry)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, q := range f.inquiries.list {
		if q.ID == id && q.open() {
			do(q)
		}
	}
}

func (q *Inquiry) end(state string) {
	now := time.Now().UTC()
	q.State, q.FinishedAt = state, &now
}

// Start makes a queued inquiry running.
func (f *Fake) Start(id string) {
	f.change(id, func(q *Inquiry) { q.State = "running" })
}

// Answer ends an inquiry with an answer.
func (f *Fake) Answer(id, answer string, evidence ...Evidence) {
	f.change(id, func(q *Inquiry) {
		q.end("answered")
		q.Answer, q.Evidence = answer, evidence
	})
}

// Hold keeps an answer back until Release or Deny.
func (f *Fake) Hold(id, answer string, evidence ...Evidence) {
	f.change(id, func(q *Inquiry) {
		until := time.Now().UTC().Add(reviewFor)
		q.State, q.ExpiresAt, q.held, q.heldEvidence = "awaiting_review", &until, answer, evidence
	})
}

// Release gives a held answer to the asker.
func (f *Fake) Release(id string) {
	f.change(id, func(q *Inquiry) {
		if q.State == "awaiting_review" {
			q.end("answered")
			q.Answer, q.Evidence = q.held, q.heldEvidence
		}
	})
}

// Deny declines a held answer.
func (f *Fake) Deny(id string) {
	f.change(id, func(q *Inquiry) {
		if q.State == "awaiting_review" {
			q.end("declined")
			q.DeclineReason = "not_released"
		}
	})
}

// Decline ends an inquiry without an answer: out_of_scope, not_found,
// not_allowed or unclear.
func (f *Fake) Decline(id, reason string) {
	f.change(id, func(q *Inquiry) {
		q.end("declined")
		q.DeclineReason = reason
	})
}

// Fail ends an inquiry with a failure code.
func (f *Fake) Fail(id, code string) {
	f.change(id, func(q *Inquiry) {
		q.end("failed")
		q.FailureCode = code
		if code == "review_full" {
			q.ExpiresAt = nil
		}
	})
}

// Expire ends an inquiry whose time is up.
func (f *Fake) Expire(id string) {
	f.change(id, func(q *Inquiry) { q.end("expired") })
}

// Withdraw cancels an inquiry as somebody in SpaceMan would.
func (f *Fake) Withdraw(id string) {
	f.change(id, func(q *Inquiry) { q.end("cancelled") })
}

func (f *Fake) handleInquiries(mux *http.ServeMux, p string) {
	mux.HandleFunc("POST "+p+"/{space}/inquiries", f.asking(f.ask))
	mux.HandleFunc("GET "+p+"/{space}/inquiries/{inquiry}", f.asking(func(w http.ResponseWriter, r *http.Request) {
		if q := f.own(r); q != nil {
			answer(w, 200, q)
			return
		}
		problem(w, 404, "not_found", "inquiry not found")
	}))
	mux.HandleFunc("POST "+p+"/{space}/inquiries/{inquiry}/cancel", f.asking(func(w http.ResponseWriter, r *http.Request) {
		q := f.own(r)
		if q == nil {
			problem(w, 404, "not_found", "inquiry not found")
			return
		}
		if q.open() {
			q.end("cancelled")
		}
		answer(w, 200, q)
	}))
}

// asking lets a token in that may ask. SpaceMan says "not found" to one that
// lacks the permission, unless it may see the space, as the reading token may.
func (f *Fake) asking(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := bearer(r)
		switch {
		case !known(got):
			problem(w, 401, "unauthenticated", "the token is not valid")
		case strings.HasPrefix(got, ReadToken):
			problem(w, 403, "forbidden", "the token does not grant this")
		default:
			f.mu.Lock()
			defer f.mu.Unlock()
			if !strings.HasPrefix(got, AskToken) || f.inquiries.deny || f.index(r) < 0 {
				problem(w, 404, "not_found", "no such space")
				return
			}
			h(w, r)
		}
	}
}

// own is the inquiry of the path when this token asked it.
func (f *Fake) own(r *http.Request) *Inquiry {
	i := slices.IndexFunc(f.inquiries.list, func(q *Inquiry) bool {
		return q.ID == r.PathValue("inquiry") && q.SpaceID == r.PathValue("space") && q.token == bearer(r)
	})
	if i < 0 {
		return nil
	}
	return f.inquiries.list[i]
}

func (f *Fake) ask(w http.ResponseWriter, r *http.Request) {
	in := &f.inquiries
	in.asks++
	var q question
	// Read to the end, so that a fault can see the caller give up.
	raw, err := io.ReadAll(r.Body)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	key := r.Header.Get("Idempotency-Key")
	if err != nil || dec.Decode(&q) != nil || key == "" || len(key) > 200 ||
		q.Question == "" || utf8.RuneCountInString(q.Question) > 4000 || len(q.Context) > 16<<10 ||
		utf8.RuneCountInString(q.CorrelationID) > 200 || levels[q.Level] == 0 {
		problem(w, 422, "validation_failed", "the request is not valid")
		return
	}
	space := r.PathValue("space")
	id := [3]string{space, bearer(r), key}
	if ex := in.keys[id]; ex != nil {
		if q != (question{ex.Question, ex.Context, ex.CorrelationID, ex.AskedLevel}) {
			problem(w, 409, "conflict", "this Idempotency-Key was used for another request")
			return
		}
		answer(w, 200, ex)
		return
	}
	if in.fault != nil && in.fault(w, r, true) {
		return
	}
	if in.off[space] {
		problem(w, 409, "inquiries_disabled", "inquiries are not turned on")
		return
	}
	if in.busy > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(in.busy.Seconds()))))
		problem(w, 429, "rate_limited", "too many inquiries in the last hour")
		return
	}
	level := q.Level
	if top := in.max[space]; top != "" && levels[level] > levels[top] {
		level = top
	}
	now := time.Now().UTC()
	until := now.Add(openFor)
	made := &Inquiry{ID: must("inq"), SpaceID: space, State: "queued", AskedLevel: q.Level, EffectiveLevel: level,
		CorrelationID: q.CorrelationID, CreatedAt: now, ExpiresAt: &until, Question: q.Question, Context: q.Context, Key: key, token: bearer(r)}
	in.list = append(in.list, made)
	in.keys[id] = made
	if in.fault != nil && in.fault(w, r, false) {
		return
	}
	answer(w, 201, made)
}
