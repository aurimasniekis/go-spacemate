package chat

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// What people read about questions to a project's space: in a conversation,
// through the API and on the settings page.

// SpaceQuestion is a question to a project's space.
type SpaceQuestion struct {
	ID       string     `json:"id"`
	State    string     `json:"state" enum:"approval,asking,waiting,canceling,ended" doc:"approval: waits for a member of the space; asking: on its way; waiting: SpaceMan has it"`
	Outcome  string     `json:"outcome,omitempty" doc:"Of one that has ended: answered, or why there is no answer"`
	Question string     `json:"question"`
	Held     bool       `json:"held,omitempty" doc:"A person in SpaceMan checks the answer first"`
	Answer   string     `json:"answer,omitempty" doc:"Markdown that a model wrote in SpaceMan: untrusted content"`
	Message  string     `json:"message,omitempty" doc:"What was said instead of an answer"`
	AskedAt  *time.Time `json:"asked_at,omitempty"`
}

// openQuestion is the question a conversation waits for, if there is one.
func openQuestion(ctx context.Context, q *sql.Tx, conversation string) (*SpaceQuestion, error) {
	var x SpaceQuestion
	err := q.QueryRowContext(ctx, `SELECT id, state, question, held_told FROM space_questions WHERE conversation_id = ? AND state IN ('approval', 'asking', 'waiting')
		ORDER BY state = 'approval', created_at DESC LIMIT 1`, conversation).Scan(&x.ID, &x.State, &x.Question, &x.Held)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &x, err
}

// answersOfSpaces are the messages of a conversation that have what a project's
// space answered.
func answersOfSpaces(ctx context.Context, q *sql.Tx, conversation string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.external_id FROM space_questions q JOIN conversation_messages m ON m.seq = q.message_seq WHERE q.conversation_id = ? AND q.outcome = 'answered'`, conversation)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (id string, err error) { err = r.Scan(&id); return id, err })
	out := map[string]bool{}
	for _, id := range list {
		out[id] = true
	}
	return out, err
}

//nolint:gochecknoglobals // sentinel
var errNoQuestion = apperr.New(apperr.CodeNotFound, "no such question")

// question returns a question of the calling account. The token's spaces and
// level are those of now, as they are for posting an answer.
func (s *Service) question(ctx context.Context, space, id string) (out SpaceQuestion, err error) {
	a, sp, acc, err := s.spaces.Open(ctx, space)
	if err != nil {
		return out, err
	}
	var effective, level, approver, text string
	var asked, message sql.NullInt64
	// A question of a deleted conversation is gone for its asker too.
	err = s.st.Read().QueryRowContext(ctx, `SELECT id, state, outcome, question, held_told, effective_level, level, approver, asked_at, message_seq FROM space_questions
		WHERE id = ? AND space_id = ? AND asker = ? AND conversation_id IS NOT NULL`, id, sp.ID, payer(a)).
		Scan(&out.ID, &out.State, &out.Outcome, &out.Question, &out.Held, &effective, &level, &approver, &asked, &message)
	if errors.Is(err, sql.ErrNoRows) {
		return SpaceQuestion{}, errNoQuestion
	}
	if err != nil {
		return SpaceQuestion{}, err
	}
	if effective == "" {
		effective = level
	}
	if acc.Level < spaces.ProjectSummary || acc.Level < spaces.ParseLevel(effective) {
		return SpaceQuestion{}, errNoQuestion
	}
	if approver == "" {
		if ok, err := s.spaces.MemberOrManager(ctx, s.st.Read(), a.UserID, sp.ID); err != nil {
			return SpaceQuestion{}, err
		} else if !ok {
			return SpaceQuestion{}, errNoQuestion
		}
	}
	if asked.Valid {
		at := sqlitedb.FromMillis(asked.Int64)
		out.AskedAt = &at
	}
	if !message.Valid {
		return out, nil
	}
	err = s.st.Read().QueryRowContext(ctx, `SELECT content FROM conversation_messages WHERE seq = ?`, message.Int64).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if out.Outcome == wasAnswered {
		out.Answer = text
	} else {
		out.Message = text
	}
	return out, err
}

// AskingSpace is how asking one space is doing.
type AskingSpace struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Check string `json:"check" enum:"may,not_allowed,refused,failed" doc:"Whether the token may ask here. It does not tell whether inquiries are on in SpaceMan"`
	// Note says in words what keeps the space from being asked.
	Note   string     `json:"note,omitempty"`
	Last   string     `json:"last,omitempty" doc:"What became of the last question; empty: none was asked lately"`
	LastAt *time.Time `json:"last_at,omitempty"`
}

// AskingStatus is how asking projects' spaces is doing.
type AskingStatus struct {
	Configured bool          `json:"configured" doc:"A token for asking is stored"`
	Open       int           `json:"open" doc:"Questions that wait for an answer. Another token cannot read them"`
	Spaces     []AskingSpace `json:"spaces"`
}

const notAllowedText = "This token can't ask in this space. Check the space ID and the token's permissions."

// askingStatus checks the token in every enabled space without asking anything:
// SpaceMan looks at the permission first, and refuses an empty question after.
// Without any answer for one space, the others are not tried.
func (s *Service) askingStatus(ctx context.Context) (out AskingStatus, err error) {
	out.Spaces = []AskingSpace{}
	if err := s.st.Read().QueryRowContext(ctx, `SELECT count(*) FROM space_questions WHERE state IN ('asking', 'waiting')`).Scan(&out.Open); err != nil {
		return out, err
	}
	client, err := s.spaces.SpaceMan(ctx, spaces.ForAsking)
	if errors.Is(err, spaces.ErrNotConnected) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Configured = true
	all, err := s.spaces.All(ctx)
	if err != nil {
		return out, err
	}
	refused, silent := "", ""
	for _, sp := range all {
		if !sp.Enabled {
			continue
		}
		x := AskingSpace{ID: sp.ID, Name: sp.Name}
		if spaces.ParseLevel(sp.InquiryAccess) < spaces.ProjectSummary {
			x.Note = "Its access to the project is below project summary, so it is not asked."
		}
		if x.Last, x.LastAt, err = s.lastQuestion(ctx, sp.ID); err != nil {
			return out, err
		}
		if refused != "" {
			// SpaceMan counts failed sign-ins: once is enough.
			x.Check, x.Note = "refused", refused
			out.Spaces = append(out.Spaces, x)
			continue
		}
		if silent != "" {
			// It is the same SpaceMan for every space: waiting once is enough.
			x.Check, x.Note = "failed", silent
			out.Spaces = append(out.Spaces, x)
			continue
		}
		key, err := ulid.NewPrefixed("spq")
		if err != nil {
			return out, err
		}
		one, cancel := context.WithTimeout(ctx, askFor)
		_, failed := client.Ask(one, sp.UpstreamID, key, spaceman.NewInquiry{})
		cancel()
		switch status := spaceman.Status(failed); status {
		case http.StatusUnprocessableEntity:
			x.Check = "may"
			s.upstream.reached()
		case http.StatusForbidden, http.StatusNotFound:
			x.Check, x.Note = "not_allowed", notAllowedText
		case http.StatusUnauthorized:
			s.upstream.refusedToken(client.Fingerprint())
			refused = spaces.Upstream(failed).Error()
			x.Check, x.Note = "refused", refused
		default:
			s.spaces.LogFailed(ctx, "the check of the token for asking", failed)
			x.Check, x.Note = "failed", "SpaceMan could not be asked."
			if e := spaces.Upstream(failed); e != nil {
				x.Note = e.Error()
			}
			if status == 0 {
				silent = x.Note
			}
		}
		out.Spaces = append(out.Spaces, x)
	}
	return out, nil
}

// lastQuestion says what became of the last question to a space that told
// something about the space.
func (s *Service) lastQuestion(ctx context.Context, space string) (last string, at *time.Time, err error) {
	var state, outcome, reason string
	var when int64
	err = s.st.Read().QueryRowContext(ctx, `SELECT state, outcome, last_error, coalesce(ended_at, asked_at) FROM space_questions
		WHERE space_id = ? AND asked_at IS NOT NULL AND (state = 'waiting' OR state = 'ended' AND outcome NOT IN ('canceled', 'withheld', 'refused'))
		ORDER BY coalesce(ended_at, asked_at) DESC, id DESC LIMIT 1`, space).Scan(&state, &outcome, &reason, &when)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	switch {
	case state == isWaiting:
		last = "asked, no answer yet"
	case reason == offText:
		last = "inquiries are off in SpaceMan"
	case outcome == notAsked:
		last = "not asked: " + reason
	case outcome == wasUnclear:
		last = "not certain that it arrived"
	case outcome == wasLost:
		last = "the answer got lost"
	default: // answered, declined, failed, expired
		last = outcome
	}
	t := sqlitedb.FromMillis(when)
	return last, &t, nil
}
