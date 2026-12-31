package chat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

const (
	// askAgainFor is how long a question that may not have arrived is sent again.
	askAgainFor = 10 * time.Minute
	// lostAfter is longer than SpaceMan takes for any question: an hour, and
	// three days of review.
	lostAfter = 76 * time.Hour
	// between is the time between two calls to SpaceMan.
	between = time.Second
	// soon is when an answer is looked at again that came before the request
	// itself was answered.
	soon       = 5 * time.Second
	slow       = 5 * time.Minute
	firstPause = 5 * time.Second
	maxAnswer  = 8000 // characters
	maxSources = 5
)

// pace is how long to wait before a question is looked up again that was asked
// this long ago. held: a person in SpaceMan looks at the answer.
func pace(age time.Duration, held bool) time.Duration {
	switch {
	case held || age >= time.Hour:
		return slow
	case age >= 10*time.Minute:
		return time.Minute
	}
	return 15 * time.Second
}

// reached forgets that SpaceMan had trouble.
func (u *upstream) reached() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.quiet, u.pause, u.refused = time.Time{}, 0, ""
}

// troubled takes a failed call and returns how long to wait. When SpaceMan does
// not answer, or not properly, all questions wait together instead of each
// finding that out.
func (u *upstream) troubled(fingerprint string, err error, now time.Time) time.Duration {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch status := spaceman.Status(err); {
	case status == 401:
		u.refused = fingerprint
		return slow
	case status == 0 || status >= 500:
		u.pause = min(slow, max(firstPause, 2*u.pause))
		wait := max(u.pause, retryAfter(err))
		u.quiet = now.Add(wait)
		return wait
	case status == 429:
		return max(time.Minute, retryAfter(err))
	}
	return slow
}

// rest is how long SpaceMan is left alone with this token; 0: ask.
func (u *upstream) rest(fingerprint string, now time.Time) time.Duration {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.refused != "" && u.refused == fingerprint {
		return time.Minute // to see a new token soon; this one is not used
	}
	return max(0, u.quiet.Sub(now))
}

// AskProjects follows the questions to projects' spaces until ctx ends.
func (s *Service) AskProjects(ctx context.Context) {
	// On its own, so that a platform that is slow holds up no question.
	var signs sync.WaitGroup
	signs.Go(func() { s.showSigns(ctx) })
	defer signs.Wait()
	for ctx.Err() == nil {
		called, found, err := s.nextQuestion(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("follow a question to a space", "error", err)
		}
		if found && !called && err == nil {
			continue
		}
		wake, wait := s.wakeQuestions, between
		if called {
			wake = nil // the pace holds, whatever is new
		} else {
			wait = s.dueQuestion(ctx)
		}
		select {
		case <-ctx.Done():
		case <-wake:
		case <-time.After(wait):
		}
	}
}

// dueQuestion is how long until a question is due.
func (s *Service) dueQuestion(ctx context.Context) time.Duration {
	var at sql.NullInt64
	if err := s.st.Read().QueryRowContext(ctx, `SELECT min(next_attempt_at) FROM space_questions WHERE state <> 'ended'`).Scan(&at); err != nil || !at.Valid {
		return idle
	}
	return min(idle, max(100*time.Millisecond, sqlitedb.FromMillis(at.Int64).Sub(s.now())))
}

// nextQuestion takes the question that is due longest. found says there was
// one, called that SpaceMan was asked.
func (s *Service) nextQuestion(ctx context.Context) (called, found bool, err error) {
	now := s.now()
	var q spaceQuestion
	err = s.st.Tx(ctx, "question.take", func(tx *sqlitedb.Tx) error {
		q, err = scanQuestion(tx.QueryRowContext(ctx, `UPDATE space_questions SET next_attempt_at = ?, attempts = attempts + 1 WHERE id = (SELECT id FROM space_questions WHERE state <> 'ended' AND next_attempt_at <= ?
			ORDER BY next_attempt_at, id LIMIT 1) RETURNING `+questionColumns, now.Add(locked).UnixMilli(), now.UnixMilli()).Scan)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	age := now.Sub(q.asked)
	never := q.attempts <= 1 // nothing was sent yet
	switch {
	case q.state == needsApproval:
		return false, true, s.endQuietly(ctx, q, notApproved)
	// One stopped while it was being sent may have arrived: it is asked for
	// once more with the same key, to get the ID to cancel.
	case q.state == isCanceling && (age > lostAfter || q.inquiry == "" && (never || q.asked.IsZero() || q.question == "" || age > askAgainFor)):
		return false, true, s.endQuietly(ctx, q, wasCanceled)
	case q.state == isAsking && age > askAgainFor && never:
		return false, true, s.settle(ctx, q, ending{outcome: notAsked, text: "The question was not asked. SpaceMan could not be reached."})
	case q.state == isAsking && age > askAgainFor:
		return false, true, s.settle(ctx, q, ending{outcome: wasUnclear, text: "It is not certain that the project's space got the question. You can ask again."})
	case q.state == isWaiting && age > lostAfter:
		return false, true, s.settle(ctx, q, lost("no end"))
	}
	client, err := s.spaces.SpaceMan(ctx, spaces.ForAsking)
	if errors.Is(err, spaces.ErrNotConnected) {
		return false, true, s.postpone(ctx, q, time.Minute)
	} else if err != nil {
		return false, true, err
	}
	if wait := s.upstream.rest(client.Fingerprint(), now); wait > 0 {
		return false, true, s.postpone(ctx, q, wait)
	}
	if q.state == isCanceling && q.inquiry == "" {
		return true, true, s.findCanceled(ctx, client, q, now)
	}
	if q.state == isAsking {
		if q.credential != client.Fingerprint() {
			// The key is another one for the new token: asking again could ask twice.
			if !never {
				return false, true, s.settle(ctx, q, lost("the token was replaced"))
			}
			if _, err := s.st.Write().ExecContext(ctx, `UPDATE space_questions SET credential = ? WHERE id = ?`, client.Fingerprint(), q.id); err != nil {
				return false, true, err
			}
		}
		outcome, why, err := s.send(ctx, client, &q, s.zone(ctx))
		if err != nil || outcome == "" {
			return true, true, err
		}
		if outcome == wasLost {
			return true, true, s.settle(ctx, q, lost(why))
		}
		return true, true, s.settle(ctx, q, ending{outcome: outcome, reason: why, text: "The question was not asked. " + why})
	}
	if q.state == isWaiting {
		// The answer comes after that to the request itself.
		if _, finished, err := requestOf(ctx, s.st.Read(), q); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, true, err
		} else if err == nil && !finished {
			return false, true, s.postpone(ctx, q, soon)
		}
	}
	return true, true, s.look(ctx, client, q, now)
}

// findCanceled asks again for a question that was stopped before its ID was
// known. SpaceMan answers a repeated key with the first inquiry, which is
// canceled next.
func (s *Service) findCanceled(ctx context.Context, client *spaceman.Client, q spaceQuestion, now time.Time) error {
	if q.credential != client.Fingerprint() {
		// The key is another one for the new token.
		return s.endQuietly(ctx, q, wasCanceled)
	}
	one, cancel := context.WithTimeout(ctx, askFor)
	got, err := client.Ask(one, q.upstream, q.id, spaceman.NewInquiry{Question: q.question, Context: q.context, CorrelationID: q.id, Level: q.level})
	cancel()
	if stops := ctx.Err(); stops != nil {
		return stops
	}
	if err != nil {
		if certainlyNot(err) || spaceman.Status(err) == 409 {
			return s.endQuietly(ctx, q, wasCanceled)
		}
		wait := max(s.upstream.troubled(client.Fingerprint(), err, now), retryAfter(err))
		_, uerr := s.st.Write().ExecContext(ctx, `UPDATE space_questions SET next_attempt_at = ?, last_error = ? WHERE id = ? AND state = 'canceling'`,
			now.Add(wait).UnixMilli(), clean(secret.Cause(err), 500), q.id)
		return uerr
	}
	s.upstream.reached()
	_, err = s.st.Write().ExecContext(ctx, `UPDATE space_questions SET inquiry_id = ?, context = '', next_attempt_at = ? WHERE id = ? AND state = 'canceling'`, got.ID, now.UnixMilli(), q.id)
	return err
}

func lost(why string) ending {
	return ending{outcome: wasLost, reason: why, text: "The answer of the project's space got lost. Please ask again."}
}

// postpone gives a question back that SpaceMan was not asked about.
func (s *Service) postpone(ctx context.Context, q spaceQuestion, wait time.Duration) error {
	_, err := s.st.Write().ExecContext(ctx, `UPDATE space_questions SET next_attempt_at = ?, attempts = attempts - 1 WHERE id = ? AND state = ?`, s.now().Add(wait).UnixMilli(), q.id, q.state)
	return err
}

func (s *Service) endQuietly(ctx context.Context, q spaceQuestion, outcome string) error {
	return s.st.Tx(ctx, "question.end", func(tx *sqlitedb.Tx) error {
		_, err := s.end(ctx, tx, q, outcome, "")
		return err
	})
}

// look asks SpaceMan how far a question is, or cancels it there.
func (s *Service) look(ctx context.Context, client *spaceman.Client, q spaceQuestion, now time.Time) error {
	call := client.Inquiry
	if q.state == isCanceling {
		call = client.CancelInquiry
	}
	one, cancel := context.WithTimeout(ctx, askFor)
	got, err := call(one, q.upstream, q.inquiry)
	cancel()
	if stops := ctx.Err(); stops != nil {
		return stops // it is due again after the restart
	}
	if err != nil && spaceman.Status(err) != 404 {
		wait := max(s.upstream.troubled(client.Fingerprint(), err, now), retryAfter(err))
		s.log.Warn("a question to a space could not be looked up", "question", q.id, "status", spaceman.Status(err), "error", secret.Cause(err))
		_, uerr := s.st.Write().ExecContext(ctx, `UPDATE space_questions SET next_attempt_at = ?, last_error = ? WHERE id = ? AND state = ?`,
			now.Add(wait).UnixMilli(), clean(secret.Cause(err), 500), q.id, q.state)
		return uerr
	}
	s.upstream.reached()
	if q.state == isCanceling {
		return s.endQuietly(ctx, q, wasCanceled)
	}
	if err != nil {
		return s.settle(ctx, q, lost("SpaceMan does not know it"))
	}
	if spaces.ParseLevel(got.EffectiveLevel) > spaces.Disabled {
		q.effective = got.EffectiveLevel
	}
	switch got.State {
	case "queued", "running", "awaiting_review":
		held := got.State == "awaiting_review"
		if held && !q.held {
			if err := s.tellHeld(ctx, q); err != nil {
				return err
			}
		}
		_, err := s.st.Write().ExecContext(ctx, `UPDATE space_questions SET next_attempt_at = ?, last_error = '' WHERE id = ? AND state = 'waiting'`, now.Add(pace(now.Sub(q.asked), held)).UnixMilli(), q.id)
		return err
	case "answered":
		if strings.TrimSpace(got.Answer) != "" {
			return s.settle(ctx, q, ending{outcome: wasAnswered, text: answerText(q.question, got)})
		}
		return s.settle(ctx, q, ending{outcome: "failed", reason: "an empty answer", text: failedText})
	case "declined":
		return s.settle(ctx, q, ending{outcome: got.State, reason: got.DeclineReason, text: declinedText(got.DeclineReason)})
	case "failed":
		s.log.Warn("a question to a space failed there", "question", q.id, "code", clean(got.FailureCode, 100))
		return s.settle(ctx, q, ending{outcome: got.State, reason: clean(got.FailureCode, 100), text: failedText})
	case "expired":
		return s.settle(ctx, q, ending{outcome: got.State, text: "Nobody in the project's space got to the question within an hour. You can ask again."})
	case "cancelled":
		// The same end as when it is stopped here, so that it has one name.
		return s.settle(ctx, q, ending{outcome: wasCanceled, reason: "canceled in SpaceMan", text: "The question was canceled there."})
	}
	// A state this version does not know may still go on.
	s.log.Warn("SpaceMan has an unknown state for a question", "question", q.id, "state", clean(got.State, 100))
	_, err = s.st.Write().ExecContext(ctx, `UPDATE space_questions SET next_attempt_at = ? WHERE id = ? AND state = 'waiting'`, now.Add(slow).UnixMilli(), q.id)
	return err
}

const failedText = "The project's space could not answer. You can ask again later."

func declinedText(reason string) string {
	switch reason {
	case "out_of_scope":
		return "The question is outside what the project's space answers."
	case "not_found":
		return "The project's space did not find an answer in the files it may read."
	case "not_allowed":
		return "The project's space is not allowed to answer this."
	case "unclear":
		return "The project's space did not understand the question. Please ask more precisely."
	case "not_released":
		return "The project's space decided not to answer this."
	}
	return "The project's space did not answer the question."
}

// notToldText is said in private when an answer came that may not be told.
const notToldText = "The project's space answered, but you may not see that any more."

// ending is how a question ends, and what is said about it.
type ending struct{ outcome, reason, text string }

// hears decides whether whoever asked may be told what came of a question now,
// where they asked. gone says why the place itself is not there any more, not
// why the person may not see it.
func (s *Service) hears(ctx context.Context, tx *sqlitedb.Tx, q spaceQuestion, in Incoming) (to Destination, gone, not string, err error) {
	at, err := s.spot(ctx, tx, in, q.space)
	if err != nil || at.gone != "" {
		return at.to, at.gone, "", err
	}
	to = at.to
	if in.Platform == Telegram {
		// There are no threads, and the chat may have gone on.
		to.ReplyTo = in.Message.ID
	}
	_, acc, err := at.scope.Look(ctx, tx)
	if err != nil && !errors.Is(err, spaces.ErrNoSpace) {
		return to, "", "", err
	}
	level := q.effective
	if level == "" {
		level = q.level
	}
	if acc.Level < spaces.ProjectSummary || acc.Level < spaces.ParseLevel(level) {
		return to, "", "The person may not see this any more.", nil
	}
	if q.approver == "" { // a member asked, and may be none now
		if ok, err := s.spaces.MemberOrManager(ctx, tx, at.scope.Actor.UserID, q.space); err != nil || !ok {
			return to, "", "The person is not a member of the space any more.", err
		}
	}
	return to, "", "", nil
}

// settle ends a question and says what came of it, both or neither.
func (s *Service) settle(ctx context.Context, q spaceQuestion, e ending) error {
	return s.st.Tx(ctx, "question.settle", func(tx *sqlitedb.Tx) error {
		in, _, err := requestOf(ctx, tx, q)
		if errors.Is(err, sql.ErrNoRows) { // deleted, and there is nowhere to say it
			_, err := s.end(ctx, tx, q, wasCanceled, "the conversation was deleted")
			return err
		}
		if err != nil {
			return err
		}
		to, gone, not, err := s.hears(ctx, tx, q, in)
		if err != nil {
			return err
		}
		if gone != "" || not != "" {
			answered := e.outcome == wasAnswered
			if ok, err := s.end(ctx, tx, q, wasWithheld, gone+not); err != nil || !ok {
				return err
			}
			if !answered || gone != "" || !in.Private && !to.Private {
				return nil
			}
			_, err := s.tell(ctx, tx, q, in, to, questionKey+q.id, notToldText)
			return err
		}
		if ok, err := s.end(ctx, tx, q, e.outcome, e.reason); err != nil || !ok {
			return err
		}
		seq, err := s.tell(ctx, tx, q, in, to, questionKey+q.id, e.text)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE space_questions SET message_seq = ? WHERE id = ?`, seq, q.id); err != nil {
			return err
		}
		if in.Platform != Web {
			return nil
		}
		// Nobody may be looking at the conversation any more.
		text := "The project's space answered: "
		if e.outcome != wasAnswered {
			text = "No answer from the project's space: "
		}
		id, err := ulid.NewPrefixed("ntf")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO notifications (id, user_id, kind, conversation_id, text, created_at) VALUES (?, ?, 'space_question', ?, ?, ?)`,
			id, in.Actor.UserID, q.conversation, text+oneLine(q.question, 200), tx.NowMillis()); err != nil {
			return err
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "notification", Action: "create", ID: id})
	})
}

// tell stores a message about a question in its conversation and sends it.
func (s *Service) tell(ctx context.Context, tx *sqlitedb.Tx, q spaceQuestion, in Incoming, to Destination, key, text string) (seq int64, err error) {
	if err := saveMessage(ctx, tx, q.conversation, "answer", Message{ID: key, AuthorName: "SpaceMate", Kind: Assistant, Text: text, ReplyTo: in.Message.ID, At: tx.Now()}); err != nil {
		return 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT seq FROM conversation_messages WHERE conversation_id = ? AND external_id = ?`, q.conversation, key).Scan(&seq); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE conversations SET updated_at = ? WHERE id = ?`, tx.NowMillis(), q.conversation); err != nil {
		return 0, err
	}
	if in.Platform == Web {
		return seq, nil
	}
	return seq, s.enqueue(ctx, tx, outgoing{Key: key, Platform: in.Platform, Kind: "answer", Conversation: q.conversation, To: to, Body: text})
}

// tellHeld says once that a person in SpaceMan looks at the answer first.
func (s *Service) tellHeld(ctx context.Context, q spaceQuestion) error {
	const text = "Somebody checks the answer of the project's space first. That can take up to three days."
	return s.st.Tx(ctx, "question.held", func(tx *sqlitedb.Tx) error {
		ok, err := store.Changed(ctx, tx, `UPDATE space_questions SET held_told = 1 WHERE id = ? AND state = 'waiting' AND held_told = 0`, q.id)
		if err != nil || !ok {
			return err
		}
		in, _, err := requestOf(ctx, tx, q)
		if err != nil {
			return err
		}
		to, gone, not, err := s.hears(ctx, tx, q, in)
		if err != nil || gone != "" || not != "" {
			return err
		}
		if in.Platform != Web {
			return s.enqueue(ctx, tx, outgoing{Key: questionKey + q.id + ":held", Platform: in.Platform, Kind: "notice", Conversation: q.conversation, To: to, Body: text})
		}
		if err := saveMessage(ctx, tx, q.conversation, "notice", Message{ID: questionKey + q.id + ":held", AuthorName: "SpaceMate", Kind: Assistant, Text: text, ReplyTo: in.Message.ID, At: tx.Now()}); err != nil {
			return err
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "conversation", Action: "update", ID: q.conversation})
	})
}

// mayTell looks directly before a message about a question is sent whether it
// may still be: it can have waited in the outbox for a day. stop says why not;
// otherwise body is what to send.
func (s *Service) mayTell(ctx context.Context, key, body string) (send, stop string, err error) {
	id, part, _ := strings.Cut(strings.TrimPrefix(key, questionKey), ":")
	err = s.st.Tx(ctx, "question.tell", func(tx *sqlitedb.Tx) error {
		send, stop = body, ""
		var outcome string
		q, err := scanQuestion(tx.QueryRowContext(ctx, `SELECT `+questionColumns+` FROM space_questions WHERE id = ?`, id).Scan)
		if err == nil {
			err = tx.QueryRowContext(ctx, `SELECT outcome FROM space_questions WHERE id = ?`, id).Scan(&outcome)
		}
		if errors.Is(err, sql.ErrNoRows) {
			stop = "The question is not there any more."
			return nil
		}
		if err != nil {
			return err
		}
		if (part == "allow" || part == "later") && q.state != needsApproval || part == "held" && q.state != isWaiting {
			stop = "The question has gone on."
			return nil
		}
		in, _, err := requestOf(ctx, tx, q)
		if errors.Is(err, sql.ErrNoRows) {
			stop = "The conversation was deleted."
			return nil
		}
		if err != nil {
			return err
		}
		if part == "allow" || part == "later" {
			q.approver = "nobody yet" // who asks is no member, and need not be
		}
		to, gone, not, err := s.hears(ctx, tx, q, in)
		if err != nil || gone == "" && not == "" {
			return err
		}
		if part != "" {
			stop = gone + not
			return nil
		}
		if outcome == wasWithheld && gone == "" {
			return nil // that it may not be seen may be said
		}
		// The text goes, also where it was stored.
		answered := outcome == wasAnswered
		if stop = gone + not; answered && gone == "" && (in.Private || to.Private) {
			send, stop = notToldText, ""
		}
		if _, err := tx.ExecContext(ctx, `UPDATE outgoing_messages SET body = ? WHERE dedupe_key = ?`, map[bool]string{true: send, false: ""}[stop == ""], key); err != nil {
			return err
		}
		query, args := `UPDATE conversation_messages SET content = ? WHERE conversation_id = ? AND external_id = ?`, []any{send, q.conversation, key}
		if stop != "" {
			query, args = `DELETE FROM conversation_messages WHERE conversation_id = ? AND external_id = ?`, args[1:]
		}
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE space_questions SET outcome = ? WHERE id = ?`, wasWithheld, q.id); err != nil {
			return err
		}
		return s.record(ctx, tx, q, wasWithheld, map[string]any{"reason": gone + not, "outcome": outcome})
	})
	return send, stop, err
}

// told remembers the message on which a member can allow a question, or ends
// the question when it could not be posted.
func (s *Service) told(ctx context.Context, tx *sqlitedb.Tx, key, platform string, to Destination, external, state string) error {
	id, isOffer := strings.CutSuffix(strings.TrimPrefix(key, questionKey), ":allow")
	if !isOffer || state == "pending" {
		return nil
	}
	if state == "sent" && external != "" {
		channel := to.ChannelID
		_, err := tx.ExecContext(ctx, `UPDATE space_questions SET approval_message = ? WHERE id = ? AND state = 'approval'`, Posted{platform, to.Installation, channel, external}.key(), id)
		return err
	}
	q, err := scanQuestion(tx.QueryRowContext(ctx, `SELECT `+questionColumns+` FROM space_questions WHERE id = ? AND state = 'approval'`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.end(ctx, tx, q, notApproved, "the message for it was not posted")
	return err
}

var (
	imageRE      = regexp.MustCompile(`!\[([^\[\]]*)\]\([^()\s]*(?:\s[^()]*)?\)`)
	linkRE       = regexp.MustCompile(`\[([^\[\]]*)\]\(\s*<?([^()\s<>]*)>?(?:\s[^()]*)?\)`)
	autolinkRE   = regexp.MustCompile(`<(https://[^\s<>]+)>`)
	definitionRE = regexp.MustCompile(`(?m)^([ \t>]*)\[([^\[\]]+)\]:[ \t]*\S*.*$`)
	commentRE    = regexp.MustCompile(`(?s)<!--.*?(?:-->|$)`)
	tagRE        = regexp.MustCompile(`(?s)</?[a-zA-Z!?][^<>]*>`)
	fenceRE      = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`")
)

// unlinked breaks links in Markdown, so that every address is seen as it is.
func unlinked(text string) string {
	return strings.NewReplacer("](", "] (", "][", "] [", "]:", "] :").Replace(text)
}

// plain makes a text of an agent harmless: images and HTML go, and a link is
// written with its address, if that is https. What is left over of a link in
// some other notation is broken. The platforms keep mentions from working.
func plain(text string) string {
	text = tidy(text)
	text = imageRE.ReplaceAllString(text, "$1")
	text = definitionRE.ReplaceAllString(text, "$1$2")
	text = linkRE.ReplaceAllStringFunc(text, func(m string) string {
		p := linkRE.FindStringSubmatch(m)
		switch label, address := strings.TrimSpace(p[1]), p[2]; {
		case !strings.HasPrefix(strings.ToLower(address), "https://"):
			return label
		case label == "" || label == address:
			return address
		default:
			return label + " (" + address + ")"
		}
	})
	text = autolinkRE.ReplaceAllString(text, "$1")
	// In code a tag is only text, such as a type with its parameter.
	var b strings.Builder
	at := 0
	tags := func(s string) string {
		// Taking one out can make another of what is left around it.
		for range 8 {
			next := tagRE.ReplaceAllString(commentRE.ReplaceAllString(s, ""), "")
			if next == s {
				return s
			}
			s = next
		}
		return strings.ReplaceAll(s, "<", "") // nested on purpose
	}
	for _, code := range fenceRE.FindAllStringIndex(text, -1) {
		b.WriteString(tags(text[at:code[0]]) + text[code[0]:code[1]])
		at = code[1]
	}
	b.WriteString(tags(text[at:]))
	return strings.TrimSpace(strings.ReplaceAll(unlinked(b.String()), "![", "["))
}

// quote makes a quote of a text, with every line in it.
func quote(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " \t")
	}
	return strings.Join(lines, "\n")
}

// answerText is what is posted of an answer. It is untrusted: whoever wrote it
// read files anybody may have written.
func answerText(question string, got spaceman.Inquiry) string {
	answer := plain(got.Answer)
	if utf8.RuneCountInString(answer) > maxAnswer {
		answer = strings.TrimSpace(string([]rune(answer)[:maxAnswer])) + "\n\n… (cut: the answer was too long)"
	}
	text := fmt.Sprintf("**From the project's space**\n%s\n\n%s", plain(oneLine(question, 300)), quote(answer))
	read := []string{}
	for _, e := range got.Evidence {
		if name := strings.ReplaceAll(oneLine(tidy(e.Reference), 200), "`", "'"); name != "" && len(read) < maxSources {
			read = append(read, "`"+name+"`")
		}
	}
	if len(read) > 0 {
		text += "\n\nRead there: " + strings.Join(read, ", ")
	}
	return text
}
