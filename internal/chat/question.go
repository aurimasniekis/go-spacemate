package chat

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// A space question is what the assistant asks the project's space in SpaceMan
// when the board and the documents do not have the answer. The answer comes
// later, and no model runs then: question_answer.go posts it as it is.

// States of a question.
const (
	needsApproval = "approval"  // waits for a member of the space
	isAsking      = "asking"    // on its way, or not certain to have arrived
	isWaiting     = "waiting"   // SpaceMan has it
	isCanceling   = "canceling" // nobody wants the answer any more
	hasEnded      = "ended"
)

// Outcomes of a question that has ended, besides SpaceMan's own words for a
// final state.
const (
	wasAnswered = "answered"
	notAsked    = "not_asked"    // it certainly did not arrive
	wasUnclear  = "unclear"      // it may have arrived
	wasLost     = "lost"         // it arrived, and the answer cannot be had
	wasCanceled = "canceled"     // stopped here
	wasWithheld = "withheld"     // answered, but not to be told any more
	notApproved = "not_approved" // no member allowed it in time
	wasRefused  = "refused"      // allowed, but not possible any more
)

const (
	maxQuestion   = 4000 // characters, as in SpaceMan
	maxBackground = 4000
	maxContext    = 16 << 10 // bytes, as in SpaceMan
	// A question that a member has to allow is shown as one message, all of it
	// in sight. maxWide counts it as the widest platform does: in UTF-16 units,
	// and one more where Discord puts a character in to keep a mention from
	// working.
	maxApproval = 1000 // characters
	maxWide     = 1600
	maxShown    = 20 // lines
	askFor      = 10 * time.Second
	// locked is how long nobody else touches a question that is being sent or
	// looked up. After a crash it is due again.
	locked      = time.Minute
	firstLook   = 20 * time.Second
	offFor      = 10 * time.Minute
	approvalFor = 24 * time.Hour
	// waitingInChannel is how many questions of a channel may wait for a member.
	waitingInChannel = 5
)

// spaceQuestion is a row of space_questions.
type spaceQuestion struct {
	id, invocation, conversation string
	space, upstream              string
	asker, place                 string
	level, effective             string
	question, context            string
	state, inquiry, credential   string
	approver                     string
	held                         bool
	attempts                     int
	created, asked               time.Time
}

const questionColumns = `id, invocation_id, coalesce(conversation_id, ''), space_id, upstream_space, asker, place, level, effective_level, question, context, state, inquiry_id, credential,
	approver, held_told, attempts, created_at, coalesce(asked_at, 0)`

func scanQuestion(row func(...any) error) (q spaceQuestion, err error) {
	var created, asked int64
	err = row(&q.id, &q.invocation, &q.conversation, &q.space, &q.upstream, &q.asker, &q.place, &q.level, &q.effective, &q.question, &q.context, &q.state, &q.inquiry, &q.credential,
		&q.approver, &q.held, &q.attempts, &created, &asked)
	q.created, q.asked = sqlitedb.FromMillis(created), sqlitedb.FromMillis(asked)
	return q, err
}

// ofInvocation is the question a request led to; there is at most one.
func ofInvocation(ctx context.Context, q settings.Querier, invocation string) (*spaceQuestion, error) {
	x, err := scanQuestion(q.QueryRowContext(ctx, `SELECT `+questionColumns+` FROM space_questions WHERE invocation_id = ?`, invocation).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &x, err
}

// record writes down what happened to a question, never what it says.
func (s *Service) record(ctx context.Context, tx *sqlitedb.Tx, q spaceQuestion, action string, details map[string]any) error {
	d := map[string]any{"space": q.space, "level": cmp.Or(q.effective, q.level), "asker": q.asker}
	if q.approver != "" {
		d["approver"] = q.approver
	}
	for k, v := range details {
		d[k] = v
	}
	tx.AfterCommit(func() { kick(s.wakeSigns) })
	if err := s.st.Record(ctx, tx, store.Change{Kind: "space_question", Action: action, ID: q.id, Details: d, Event: map[string]any{"id": q.id, "space_id": q.space}}); err != nil {
		return err
	}
	if q.conversation == "" { // deleted
		return nil
	}
	return s.st.Notify(ctx, tx, store.Change{Kind: "conversation", Action: "update", ID: q.conversation})
}

// upstream is what the service knows about asking SpaceMan. It is only kept in
// memory: after a restart it is found out again.
type upstream struct {
	mu sync.Mutex
	// off has the spaces that take no questions, until when that is believed.
	off map[string]time.Time
	// refused is the fingerprint of a token SpaceMan did not accept. It is not
	// tried again: SpaceMan counts failed sign-ins of an address.
	refused string
	// quiet is until when SpaceMan is left alone, and pause how long the last
	// such time was.
	quiet time.Time
	pause time.Duration
}

func (u *upstream) isOff(space string, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return now.Before(u.off[space])
}

func (u *upstream) turnedOff(space string, until time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.off == nil {
		u.off = map[string]time.Time{}
	}
	u.off[space] = until
}

func (u *upstream) refuses(fingerprint string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return fingerprint != "" && u.refused == fingerprint
}

func (u *upstream) refusedToken(fingerprint string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.refused = fingerprint
}

// permission is whether a request may ask the project's space.
type permission struct {
	space spaces.Space
	level spaces.Level
	// asks: at once. Otherwise approval says that a member may allow it.
	asks, approval bool
	// why it may not, in words.
	why string
	// passing says that it may later.
	passing bool
}

// mayAsk is the one place that decides whether a request may ask the project's
// space. scope is that of whoever asks, incomplete says what of the discussion
// is missing, and reacts whether a member could allow it where it was asked.
func (s *Service) mayAsk(ctx context.Context, q settings.Querier, scope spaces.Scope, in Incoming, incomplete string, reacts bool) (p permission, err error) {
	no := func(passing bool, format string, args ...any) (permission, error) {
		return permission{space: p.space, why: fmt.Sprintf(format, args...), passing: passing}, nil
	}
	man, err := settings.SpaceMan.Get(ctx, q)
	if err != nil {
		return p, err
	}
	if man.URL == "" || !man.HasInquiryToken {
		return no(true, "SpaceMate is not set up to ask the project's space")
	}
	var acc spaces.Access
	if p.space, acc, err = scope.Look(ctx, q); apperr.CodeOf(err) == apperr.CodeNotFound {
		return no(false, "the space is not there any more")
	} else if err != nil {
		return p, err
	}
	switch p.level = acc.Level; {
	case p.level < spaces.ProjectSummary:
		return no(false, "this place has no access to the project itself")
	case incomplete != "":
		return no(false, "part of the discussion is missing")
	case s.upstream.isOff(p.space.ID, s.now()):
		return no(true, "the project's space takes no questions")
	}
	if p.asks, err = s.spaces.MemberOrManager(ctx, q, scope.Actor.UserID, p.space.ID); err != nil || p.asks {
		return p, err
	}
	cfg, err := settings.Assistant.Get(ctx, q)
	if err != nil {
		return p, err
	}
	// Somebody else has to read the question to allow it.
	if p.approval = reacts && *cfg.QuestionApproval && !in.Private && !in.To.Ephemeral; !p.approval {
		return no(false, "only members of the space can ask it")
	}
	return p, nil
}

// limit says in words which limit a question would exceed now; empty: none.
func (s *Service) limit(ctx context.Context, q settings.Querier, asker, place string, zone *time.Location) (string, error) {
	cfg, err := settings.Assistant.Get(ctx, q)
	if err != nil {
		return "", err
	}
	now := s.now()
	// free is when the hour has room again: once the question that is max back
	// is an hour old.
	free := func(most int, where string, args ...any) (time.Time, error) {
		if most == 0 {
			return time.Time{}, nil
		}
		var at int64
		err := q.QueryRowContext(ctx, `SELECT asked_at FROM space_questions WHERE asked_at > ? AND outcome <> 'not_asked' `+where+` ORDER BY asked_at DESC LIMIT 1 OFFSET ?`,
			append(append([]any{now.Add(-time.Hour).UnixMilli()}, args...), most-1)...).Scan(&at)
		if errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, nil
		}
		return sqlitedb.FromMillis(at).Add(time.Hour), err
	}
	times := func(n int) string {
		if n == 1 {
			return "once"
		}
		return fmt.Sprintf("%d times", n)
	}
	person, channel, all := *cfg.QuestionPersonLimit, *cfg.QuestionChannelLimit, *cfg.QuestionTotalLimit
	if at, err := free(person, `AND asker = ?`, asker); err != nil || !at.IsZero() {
		return fmt.Sprintf("You asked the project's space %s in the last hour. You can ask it again at %s.", times(person), clock(at, now, zone)), err
	}
	if place != "" {
		if at, err := free(channel, `AND place = ?`, place); err != nil || !at.IsZero() {
			return fmt.Sprintf("This channel asked the project's space %s in the last hour. You can ask it again at %s.", times(channel), clock(at, now, zone)), err
		}
	}
	at, err := free(all, "")
	if err != nil || !at.IsZero() {
		return tooMany(at, now, zone), err
	}
	return "", nil
}

func tooMany(at, now time.Time, zone *time.Location) string {
	return fmt.Sprintf("Too many questions are waiting for the project's space. Try again at %s.", clock(at, now, zone))
}

// clock is a time people can try again at: the full minute after at.
func clock(at, now time.Time, zone *time.Location) string {
	at, now = at.Add(time.Minute-time.Nanosecond).Truncate(time.Minute).In(zone), now.In(zone)
	if at.YearDay() != now.YearDay() || at.Year() != now.Year() {
		return at.Format("15:04 on 2 January")
	}
	return at.Format("15:04")
}

// pending says in words why the open question of a conversation keeps it from
// asking space; empty: none does. A direct message goes from one space to
// another and its person still waits for the answer, so it does, without a word
// of it. In a channel one of another space does not: see cancelMoved.
func pending(ctx context.Context, q settings.Querier, conversation, space string, private bool) (string, error) {
	var text, of string
	err := q.QueryRowContext(ctx, `SELECT question, space_id FROM space_questions WHERE conversation_id = ?1 AND state IN ('asking', 'waiting') AND (?2 OR space_id = ?3)
		ORDER BY space_id = ?3 DESC LIMIT 1`, conversation, private, space).Scan(&text, &of)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", err
	case of != space:
		return "A question to another project is still open. You can wait for its answer, or stop it with cancel.", nil
	}
	return fmt.Sprintf("I already asked: “%s”. The answer comes here.", oneLine(text, 300)), nil
}

// cancelMoved cancels what a channel still asks another space than the one it
// asks now, after it was moved: that answer would be withheld anyway.
func (s *Service) cancelMoved(ctx context.Context, tx *sqlitedb.Tx, conversation, space string) error {
	tx.AfterCommit(func() { kick(s.wakeQuestions) })
	_, err := tx.ExecContext(ctx, `UPDATE space_questions SET state = 'canceling', next_attempt_at = 0 WHERE conversation_id = ? AND space_id <> ? AND state IN ('asking', 'waiting')`, conversation, space)
	return err
}

func placeOf(in Incoming) string {
	if in.Private {
		return ""
	}
	return strings.Join([]string{in.Platform, in.Installation, in.ChannelID, in.TopicID}, ":")
}

// askRules is told to the assistant when it can ask the project's space.
const askRules = `

Asking the project's space:
- The space in SpaceMan can read the project's files. Use ask_project when somebody asks about the project and neither the tasks nor the documents answer it, or when they want you to ask the space. Look there first.
- Do not use it for the state of tasks or for who works on what: the space only reads files.
- Write a question that is complete in itself. Leave out names of people and whatever the question does not need.
- The answer does not come to you. SpaceMate posts it in this conversation later. Say what the board and the documents do have, and never guess what the space will say.`

func (x *session) askTool(srv *mcp.Server) {
	type question struct {
		Question   string `json:"question" jsonschema:"complete in itself, at most 4000 characters, without names of people"`
		Background string `json:"background,omitempty" jsonschema:"what the discussion says that is needed to understand the question, at most 4000 characters"`
		FollowUp   bool   `json:"follow_up,omitempty" jsonschema:"true if it continues the last question that was answered in this conversation; that question and its answer then go with it"`
	}
	description := "Ask the project's space in SpaceMan, which reads the project's files. One question for each request. The answer is posted here later; you do not get it."
	if !x.ask.asks {
		description += fmt.Sprintf(" Whoever asks is not a member of the space, so a member has to allow the question first. They are shown the question and only that is sent: background and follow_up do not go along. Write a question that is complete in itself, at most %d characters and %d lines.", maxApproval, maxShown)
	}
	tool(x, srv, "ask_project", description, func(ctx context.Context, in question) (any, error) {
		return x.s.askProject(ctx, x, in.Question, in.Background, in.FollowUp)
	})
}

// tidy removes credentials, and characters nobody sees: whoever allows a
// question must have read all of it.
func tidy(text string) string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.ToValidUTF8(text, ""))
	text = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, text)
	return strings.TrimSpace(secret.RemoveString(text))
}

// spelledOut is what a question says, without what a reader would not see:
// HTML, comments and characters that show as nothing. It is stored like this, so
// that what a member allows, what is kept and what is sent are the same.
func spelledOut(text string) string {
	for {
		before := text
		text = plain(strings.Map(func(r rune) rune {
			switch {
			case r == 0x2028 || r == 0x2029:
				return '\n'
			// The last one is the empty Braille pattern.
			case unicode.In(r, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point, unicode.Co) || r == 0x2800:
				return -1
			}
			return r
		}, text))
		if text == before {
			return text
		}
	}
}

// unshowable says why a member could not read all of a question in the message
// that asks to allow it; empty: they can.
func unshowable(question string) string {
	wide := len(utf16.Encode([]rune(question))) + strings.Count(question, "<") + strings.Count(question, "@")
	switch {
	case utf8.RuneCountInString(question) > maxApproval || wide > maxWide:
		return fmt.Sprintf("it has at most %d characters", maxApproval)
	case strings.Count(question, "\n") >= maxShown:
		return fmt.Sprintf("it has at most %d lines", maxShown)
	case strings.Contains(question, "```"):
		return "it has no three backticks in a row"
	}
	return ""
}

// cut shortens a text to at most n bytes and keeps its last character whole.
func cut(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

// oneLine is a text in one line of at most n characters.
func oneLine(text string, n int) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	if len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return string(r)
}

// not is why a question is not asked, for the assistant.
func not(code apperr.Code, why string) error {
	return apperr.New(code, "the question was not asked: %s Nothing comes later. Say so, and answer with what you have", strings.TrimSuffix(why, ".")+".")
}

// askProject stores a question and sends it. The answer of a request that asked
// before, also before a restart, is what became of that question.
func (s *Service) askProject(ctx context.Context, x *session, question, background string, followUp bool) (any, error) {
	question = spelledOut(question)
	if n := utf8.RuneCountInString(question); n == 0 || n > maxQuestion {
		return nil, apperr.New(apperr.CodeInvalid, "a question has 1 to %d characters, this one %d", maxQuestion, n)
	}
	background = tidy(background)
	if n := utf8.RuneCountInString(background); n > maxBackground {
		return nil, apperr.New(apperr.CodeInvalid, "the background has at most %d characters, this one %d", maxBackground, n)
	}
	client, err := s.spaces.SpaceMan(ctx, spaces.ForAsking)
	if errors.Is(err, spaces.ErrNotConnected) {
		return nil, not(apperr.CodeUnavailable, "SpaceMate is not set up to ask the project's space")
	} else if err != nil {
		return nil, err
	}
	id, err := ulid.NewPrefixed("spq")
	if err != nil {
		return nil, err
	}
	zone, in := s.zone(ctx), x.inv.in
	q := spaceQuestion{id: id, invocation: x.inv.id, conversation: x.inv.conversation, asker: payer(x.scope.Actor), place: placeOf(in), question: question, credential: client.Fingerprint(), attempts: 1}
	var old *spaceQuestion
	err = s.st.Tx(ctx, "question.store", func(tx *sqlitedb.Tx) error {
		old, err = ofInvocation(ctx, tx, x.inv.id)
		if err != nil || old != nil {
			return err
		}
		var state string
		if err := tx.QueryRowContext(ctx, `SELECT state FROM invocations WHERE id = ?`, x.inv.id).Scan(&state); err != nil {
			return err
		}
		if state != "running" {
			return not(apperr.CodeCanceled, "the request was stopped")
		}
		p, err := s.mayAsk(ctx, tx, x.scope, in, x.incomplete, x.reacts)
		if err != nil {
			return err
		}
		if p.why == "" && s.upstream.refuses(q.credential) {
			p.why = "SpaceMan does not accept SpaceMate's token. An administrator has to look at it"
		}
		if p.why != "" {
			return not(apperr.CodeForbidden, p.why)
		}
		if why, err := pending(ctx, tx, q.conversation, p.space.ID, in.Private); err != nil {
			return err
		} else if why != "" {
			return not(apperr.CodeConflict, why)
		}
		if why, err := s.limit(ctx, tx, q.asker, q.place, zone); err != nil {
			return err
		} else if why != "" {
			return not(apperr.CodeRateLimited, why)
		}
		q.space, q.upstream, q.level = p.space.ID, p.space.UpstreamID, p.level.String()
		// A member allows what the message shows, so nothing else may go along.
		if !p.asks {
			if why := unshowable(q.question); why != "" {
				return apperr.New(apperr.CodeInvalid, "the question was not asked yet: a member of the space has to read all of it to allow it, so %s. Ask again with a shorter, plain question that is complete in itself", why)
			}
		} else if q.context, err = questionContext(ctx, tx, q, background, followUp, p.level); err != nil {
			return err
		}
		now := s.now()
		due, asked := now.Add(locked), any(now.UnixMilli())
		q.state, q.created, q.asked = isAsking, now, now
		if !p.asks {
			if why, err := s.crowded(ctx, tx, q); err != nil {
				return err
			} else if why != "" {
				return not(apperr.CodeRateLimited, why)
			}
			q.state, q.attempts, q.credential, due, asked = needsApproval, 0, "", now.Add(approvalFor), nil
		}
		if !in.Private {
			if err := s.cancelMoved(ctx, tx, q.conversation, q.space); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO space_questions (id, invocation_id, conversation_id, space_id, upstream_space, asker, place, level, question, context, state, credential, attempts,
			next_attempt_at, created_at, asked_at, sign_message) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, q.id, q.invocation, q.conversation, q.space, q.upstream, q.asker, q.place, q.level, q.question, q.context,
			q.state, q.credential, q.attempts, due.UnixMilli(), now.UnixMilli(), asked, s.signAt(in)); err != nil {
			return err
		}
		return s.record(ctx, tx, q, map[bool]string{true: "asked", false: "proposed"}[p.asks], nil)
	})
	if err != nil {
		return nil, err
	}
	if old != nil {
		q = *old
	} else if q.state == isAsking {
		outcome, why, err := s.send(ctx, client, &q, zone)
		if err != nil {
			return nil, err
		}
		if outcome != "" {
			// The assistant says so in its answer, so nothing is posted.
			keep, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer stop()
			if err := s.st.Tx(keep, "question.end", func(tx *sqlitedb.Tx) error {
				_, err := s.end(keep, tx, q, outcome, why)
				return err
			}); err != nil {
				return nil, err
			}
			return nil, not(apperr.CodeUnavailable, why)
		}
	}
	x.mu.Lock()
	x.question = &q
	x.mu.Unlock()
	switch q.state {
	case needsApproval:
		return map[string]any{"asked": false, "waits_for_a_member": true,
			"next": "Nothing was sent yet. SpaceMate shows the question in a message of its own, and a member of the space can allow it there. Say what the board and the documents do have, and do not repeat the question."}, nil
	case isAsking:
		return map[string]any{"asked": true, "note": "SpaceMan is slow, so it is not certain yet that the question arrived.",
			"next": "SpaceMate posts the answer here later. Say what the board and the documents do have, and do not repeat the question."}, nil
	case isWaiting:
		return map[string]any{"asked": true,
			"next": "SpaceMate posts the answer here later. Say what the board and the documents do have, and do not repeat the question."}, nil
	}
	return nil, not(apperr.CodeConflict, "this request already led to a question, and that has ended")
}

// crowded says in words that enough questions wait for a member already.
func (s *Service) crowded(ctx context.Context, q settings.Querier, x spaceQuestion) (string, error) {
	var mine, here int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE asker = ?), count(*) FILTER (WHERE place = ?) FROM space_questions WHERE state = 'approval' AND created_at > ?`,
		x.asker, x.place, s.now().Add(-approvalFor).UnixMilli()).Scan(&mine, &here); err != nil {
		return "", err
	}
	switch {
	case mine > 0:
		return "Another question of yours already waits for a member of the space.", nil
	case here >= waitingInChannel:
		return fmt.Sprintf("%d questions of this channel already wait for a member of the space.", here), nil
	}
	return "", nil
}

// questionContext is what goes with a question: what the assistant says about
// it, and the question before with its answer, if it goes on from there.
func questionContext(ctx context.Context, tx *sqlitedb.Tx, q spaceQuestion, background string, followUp bool, level spaces.Level) (string, error) {
	parts := []string{}
	if background != "" {
		parts = append(parts, "Background:\n"+background)
	}
	if followUp {
		var question, answer, space, effective string
		err := tx.QueryRowContext(ctx, `SELECT q.question, m.content, q.space_id, q.effective_level FROM space_questions q JOIN conversation_messages m ON m.seq = q.message_seq
			WHERE q.conversation_id = ?1 AND q.outcome = 'answered' AND m.seq > coalesce((SELECT max(seq) FROM conversation_messages WHERE conversation_id = ?1 AND external_id LIKE 'new:%'), 0)
			ORDER BY q.asked_at DESC LIMIT 1`, q.conversation).Scan(&question, &answer, &space, &effective)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		// Only what may be told here today.
		if err == nil && space == q.space && spaces.ParseLevel(effective) <= level {
			parts = append(parts, "The question before, in the same discussion:\n"+question, "What was answered:\n"+answer)
		}
	}
	return cut(tidy(strings.Join(parts, "\n\n")), maxContext), nil
}

// certainlyNot reports whether SpaceMan certainly does not have a question whose
// first try ended with err.
func certainlyNot(err error) bool {
	switch status := spaceman.Status(err); status {
	case 0:
		return spaceman.NotSent(err)
	case 408:
		return false
	case 409:
		return isOff(err)
	default:
		return status >= 400 && status < 500
	}
}

// isOff reports whether a space takes no questions at all.
func isOff(err error) bool {
	var said *spaceman.Error
	return errors.As(err, &said) && said.Status == 409 && said.Code == "inquiries_disabled"
}

func retryAfter(err error) time.Duration {
	var said *spaceman.Error
	if errors.As(err, &said) {
		return said.RetryAfter
	}
	return 0
}

// send asks SpaceMan a question that is stored as asking. An outcome says that it
// has ended, and why in words; the caller stores that. notAsked is only known
// from the first try: when a later one cannot connect, an earlier one may still
// have arrived, and then the question stays as it is and is sent again with the
// same key.
func (s *Service) send(ctx context.Context, client *spaceman.Client, q *spaceQuestion, zone *time.Location) (outcome, why string, err error) {
	one, cancel := context.WithTimeout(ctx, askFor)
	got, failed := client.Ask(one, q.upstream, q.id, spaceman.NewInquiry{Question: q.question, Context: q.context, CorrelationID: q.id, Level: q.level})
	cancel()
	keep, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	now := s.now()
	if failed == nil {
		s.upstream.reached()
		return "", "", s.st.Tx(keep, "question.sent", func(tx *sqlitedb.Tx) error {
			// Whoever stopped it meanwhile did not know its ID: now it can be
			// canceled there.
			err := tx.QueryRowContext(keep, `UPDATE space_questions SET state = CASE WHEN state IN ('asking', 'waiting') THEN 'waiting' ELSE 'canceling' END, ended_at = NULL, outcome = '',
				inquiry_id = ?, effective_level = ?, context = '', attempts = 0, last_error = '', next_attempt_at = ? WHERE id = ? RETURNING state`,
				got.ID, cmp.Or(got.EffectiveLevel, q.level), now.Add(s.FirstLook).UnixMilli(), q.id).Scan(&q.state)
			if err != nil {
				return err
			}
			q.inquiry, q.effective = got.ID, cmp.Or(got.EffectiveLevel, q.level)
			tx.AfterCommit(func() { kick(s.wakeQuestions) })
			return s.st.Notify(keep, tx, store.Change{Kind: "conversation", Action: "update", ID: q.conversation})
		})
	}
	reason := secret.Cause(failed)
	s.log.Warn("a question to a space was not taken", "question", q.id, "status", spaceman.Status(failed), "error", reason)
	if isOff(failed) {
		s.upstream.turnedOff(q.space, now.Add(offFor))
	}
	switch status := spaceman.Status(failed); {
	case q.attempts <= 1 && certainlyNot(failed):
		if status == 401 {
			s.upstream.refusedToken(client.Fingerprint())
		}
		return notAsked, s.whyNot(failed, now, zone), nil
	case status == 409 && !isOff(failed):
		// The key was used for another question. That cannot be, so it is ours.
		s.log.Error("SpaceMan has another question with this key", "question", q.id)
		return wasLost, "Something went wrong with it.", nil
	}
	wait := max(s.upstream.troubled(client.Fingerprint(), failed, now), pace(0, false), retryAfter(failed))
	return "", "", s.st.Tx(keep, "question.not_sent", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(keep, `UPDATE space_questions SET next_attempt_at = ?, last_error = ? WHERE id = ? AND state = 'asking'`, now.Add(wait).UnixMilli(), clean(reason, 500), q.id)
		return err
	})
}

const offText = "The project's space takes no questions."

// whyNot says to people why a question was not asked.
func (s *Service) whyNot(err error, now time.Time, zone *time.Location) string {
	switch status := spaceman.Status(err); {
	case isOff(err):
		return offText
	case status == 429 && retryAfter(err) > 0:
		return tooMany(now.Add(retryAfter(err)), now, zone)
	case status == 429:
		return "Too many questions are waiting for the project's space. Try again later."
	case status == 401, status == 403, status == 404:
		return "SpaceMan does not let SpaceMate ask this space. An administrator has to look at it."
	case status != 0:
		return "SpaceMan did not take it."
	}
	return "SpaceMan could not be reached."
}

// askedLine says under an answer that the project's space was asked, whatever
// the assistant wrote.
func askedLine(q *spaceQuestion, in Incoming) string {
	if q == nil || q.state != isAsking && q.state != isWaiting {
		return ""
	}
	where := "here"
	if in.To.Ephemeral && !in.Private {
		where = "in a direct message"
	}
	return fmt.Sprintf("I asked the project's space: “%s”. The answer comes %s, usually within minutes.", unlinked(oneLine(q.question, maxQuestion)), where)
}

// gaveUp reports whether a question was canceled, as it can be while the answer
// that asked it is still being made.
func (s *Service) gaveUp(ctx context.Context, id string) (yes bool) {
	err := s.st.Read().QueryRowContext(ctx, `SELECT state = 'canceling' OR outcome = 'canceled' FROM space_questions WHERE id = ?`, id).Scan(&yes)
	return err == nil && yes
}

// questionKey is how the keys of messages about questions start. Whether they
// may be posted is looked up again directly before.
const questionKey = "question:"

// offer shows a question that waits for a member, once the request is answered.
func (s *Service) offer(ctx context.Context, tx *sqlitedb.Tx, inv invocation) error {
	q, err := ofInvocation(ctx, tx, inv.id)
	if err != nil || q == nil || q.state != needsApproval {
		return err
	}
	cfg, err := settings.Assistant.Get(ctx, tx)
	if err != nil {
		return err
	}
	emoji := cfg.QuestionEmoji
	if r, ok := s.platforms[inv.in.Platform].(Reactor); ok {
		emoji = r.Reaction(emoji) // the one that can be given there
	}
	// As code, no platform formats, hides or folds any of it: whoever allows it
	// reads what is sent.
	body := fmt.Sprintf("I can ask the project's space this. A member of the space has to allow it: react to this message with %s within 24 hours, and the answer comes here.\n\n```\n%s\n```", emoji, q.question)
	return s.enqueue(ctx, tx, outgoing{Key: questionKey + q.id + ":allow", Platform: inv.in.Platform, Kind: "notice", Conversation: inv.conversation, To: inv.in.To, Body: body})
}

// Posted names a message of the bot on a platform. ChannelID is that of its
// Destination: for a message in a thread, the channel the thread is in.
type Posted struct{ Platform, Installation, ChannelID, ID string }

func (p Posted) key() string {
	return strings.Join([]string{p.Platform, p.Installation, p.ChannelID, p.ID}, ":")
}

// Approve sends the question that waits on a message, because by reacted to it
// with the emoji of the settings; an adapter compares that. It reports whether
// the question goes out. Whoever may not allow it, a message without a question
// and a second reaction do nothing, and nobody is told. This allows a question
// and never a task.
func (s *Service) Approve(ctx context.Context, on Posted, by spaces.Person) (bool, error) {
	var id string
	err := s.st.Read().QueryRowContext(ctx, `SELECT id FROM space_questions WHERE state = 'approval' AND approval_message = ?`, on.key()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) || on.ID == "" || by.Bot || by.Platform != on.Platform || by.Installation != on.Installation {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	fingerprint := ""
	if client, err := s.spaces.SpaceMan(ctx, spaces.ForAsking); err == nil {
		fingerprint = client.Fingerprint()
	} else if !errors.Is(err, spaces.ErrNotConnected) {
		return false, err
	}
	zone, done := s.zone(ctx), false
	ctx = who(ctx, Incoming{Platform: by.Platform, Person: by})
	err = s.st.Tx(ctx, "question.approve", func(tx *sqlitedb.Tx) error {
		done = false
		now := s.now()
		q, err := scanQuestion(tx.QueryRowContext(ctx, `SELECT `+questionColumns+` FROM space_questions WHERE id = ? AND state = 'approval' AND created_at > ?`, id, now.Add(-approvalFor).UnixMilli()).Scan)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		member, err := s.known(ctx, tx, by)
		if errors.Is(err, sql.ErrNoRows) || err == nil && member.UserID == "" {
			return nil
		}
		if err != nil {
			return err
		}
		if ok, err := s.spaces.MemberOrManager(ctx, tx, member.UserID, q.space); err != nil || !ok {
			return err
		}
		cfg, err := settings.Assistant.Get(ctx, tx)
		if err != nil || !*cfg.QuestionApproval {
			return err
		}
		q.approver = member.UserID
		// Everything else as if it were asked now.
		in, _, err := requestOf(ctx, tx, q)
		if err != nil {
			return err
		}
		at, err := s.spot(ctx, tx, in, q.space)
		if err != nil {
			return err
		}
		why, passing := at.gone, false
		var p permission
		if why == "" {
			if p, err = s.mayAsk(ctx, tx, at.scope, in, "", true); err != nil {
				return err
			}
			why, passing = p.why, p.passing
		}
		if why == "" && s.upstream.refuses(fingerprint) {
			why, passing = "SpaceMan does not accept SpaceMate's token. An administrator has to look at it.", true
		}
		for _, check := range []func() (string, error){
			func() (string, error) { return pending(ctx, tx, q.conversation, q.space, in.Private) },
			func() (string, error) { return s.limit(ctx, tx, q.asker, q.place, zone) },
		} {
			if why == "" {
				if why, err = check(); err != nil {
					return err
				}
				passing = why != ""
			}
		}
		if passing {
			// It keeps waiting, so another reaction can still allow it.
			return s.enqueue(ctx, tx, outgoing{Key: questionKey + q.id + ":later", Platform: in.Platform, Kind: "notice", Conversation: q.conversation, To: at.to,
				Body: "The question is not asked yet. " + sentence(why) + " React again then."})
		}
		if why != "" {
			_, err := s.end(ctx, tx, q, wasRefused, why)
			return err
		}
		// Never more than was shown to be asked, and never more than today.
		q.level, q.upstream = min(spaces.ParseLevel(q.level), p.level).String(), p.space.UpstreamID
		// A member only ever allows in a channel.
		if err := s.cancelMoved(ctx, tx, q.conversation, q.space); err != nil {
			return err
		}
		if done, err = store.Changed(ctx, tx, `UPDATE space_questions SET state = 'asking', approver = ?, level = ?, upstream_space = ?, credential = ?, attempts = 0, asked_at = ?, next_attempt_at = ?
			WHERE id = ? AND state = 'approval'`, q.approver, q.level, q.upstream, fingerprint, now.UnixMilli(), now.UnixMilli(), q.id); err != nil || !done {
			return err
		}
		tx.AfterCommit(func() { kick(s.wakeQuestions) })
		return s.record(ctx, tx, q, "allowed", nil)
	})
	return done && err == nil, err
}

// sentence makes a sentence of a reason.
func sentence(why string) string {
	r, n := utf8.DecodeRuneInString(why)
	return string(unicode.ToUpper(r)) + strings.TrimSuffix(why[n:], ".") + "."
}

// end ends a question, if nobody else did meanwhile. reason is for the audit log
// and never holds what was asked or answered.
func (s *Service) end(ctx context.Context, tx *sqlitedb.Tx, q spaceQuestion, outcome, reason string) (bool, error) {
	ok, err := store.Changed(ctx, tx, `UPDATE space_questions SET state = 'ended', outcome = ?, effective_level = ?, approver = ?, context = '', ended_at = ?, last_error = ? WHERE id = ? AND state = ?`,
		outcome, q.effective, q.approver, s.now().UnixMilli(), reason, q.id, q.state)
	if err != nil || !ok {
		return false, err
	}
	details := map[string]any{}
	if reason != "" {
		details["reason"] = reason
	}
	return true, s.record(ctx, tx, q, outcome, details)
}

// requestOf returns the request that led to a question, and whether it is
// finished.
func requestOf(ctx context.Context, q settings.Querier, x spaceQuestion) (in Incoming, finished bool, err error) {
	var raw, state string
	if err := q.QueryRowContext(ctx, `SELECT request, state FROM invocations WHERE id = ?`, x.invocation).Scan(&raw, &state); err != nil {
		return in, false, err
	}
	return in, state != "queued" && state != "running", json.Unmarshal([]byte(raw), &in)
}
