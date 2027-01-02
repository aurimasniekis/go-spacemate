package chat

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

const (
	idle = 15 * time.Second
	// maxAttempts bounds how often a request is tried after the server
	// stopped in the middle of it.
	maxAttempts = 2
	// rolling is how long a conversation without threads (a direct message,
	// a Telegram group) goes on when nobody says anything.
	rolling = 12 * time.Hour
)

// invocation is a request the worker took.
type invocation struct {
	id, conversation string
	attempts         int
	in               Incoming
}

// Run answers requests until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if err := s.recover(ctx); err != nil && ctx.Err() == nil {
		s.log.Error("recover requests", "error", err)
	}
	defer s.wg.Wait()
	for ctx.Err() == nil {
		started, err := s.Next(ctx, func(work func()) { s.wg.Go(work) })
		if err != nil && ctx.Err() == nil {
			s.log.Error("take a request", "error", err)
		}
		if started && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-s.wake:
		case <-time.After(s.nextRequest(ctx)):
		}
	}
}

// nextRequest is how long until a request is due that waits for its time, as an
// album does.
func (s *Service) nextRequest(ctx context.Context) time.Duration {
	var at sql.NullInt64
	now := time.Now()
	if err := s.st.Read().QueryRowContext(ctx, `SELECT min(next_attempt_at) FROM invocations WHERE state = 'queued' AND next_attempt_at > ?`, now.UnixMilli()).Scan(&at); err != nil || !at.Valid {
		return idle
	}
	return min(idle, sqlitedb.FromMillis(at.Int64).Sub(now)+time.Millisecond)
}

func (s *Service) recover(ctx context.Context) error {
	return s.st.Tx(ctx, "chat.recover", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE invocations SET state = 'queued' WHERE state = 'running'`)
		return err
	})
}

// Next takes the oldest request whose conversation is not busy, unless enough
// run already, and hands the work to start.
func (s *Service) Next(ctx context.Context, start func(work func())) (bool, error) {
	cfg, err := settings.Assistant.Get(ctx, s.st.Read())
	if err != nil {
		return false, err
	}
	var inv invocation
	found := false
	err = s.st.Tx(ctx, "chat.claim", func(tx *sqlitedb.Tx) error {
		var busy int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM invocations WHERE state = 'running'`).Scan(&busy); err != nil || busy >= cfg.Concurrency {
			return err
		}
		var request string
		err := tx.QueryRowContext(ctx, `UPDATE invocations SET state = 'running', attempts = attempts + 1 WHERE id = (SELECT id FROM invocations i WHERE state = 'queued' AND next_attempt_at <= ?
			AND NOT EXISTS (SELECT 1 FROM invocations o WHERE o.conversation_id = i.conversation_id AND o.state = 'running') ORDER BY seq LIMIT 1)
			RETURNING id, conversation_id, attempts, request`, tx.NowMillis()).Scan(&inv.id, &inv.conversation, &inv.attempts, &request)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return json.Unmarshal([]byte(request), &inv.in)
	})
	if err != nil || !found {
		return false, err
	}
	start(func() { s.process(ctx, inv, cfg); kick(s.wake) })
	return true, nil
}

// reply is what a request leads to.
type reply struct {
	text  string
	state string
	err   error
	note  string // about the history
	// left says which files were not taken. It comes after the text, whatever
	// the length of that.
	left string
	// choices are offered as buttons.
	choices []Choice
	// asked says that the assistant worked on it, about this space.
	asked bool
	space string
	used  Answer
}

func said(format string, args ...any) reply {
	return reply{text: fmt.Sprintf(format, args...), state: "done"}
}

func (s *Service) process(ctx context.Context, inv invocation, cfg settings.AssistantValues) {
	began := time.Now()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.TimeoutSeconds)*time.Second)
	defer cancel()
	s.mu.Lock()
	s.running[inv.id] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, inv.id)
		s.mu.Unlock()
	}()
	var r reply
	if inv.attempts > maxAttempts {
		r = reply{text: "Something went wrong with this request twice, so I stopped. Please ask again.", state: "failed", err: errors.New("the server stopped twice during this request")}
	} else {
		r = s.answer(ctx, inv, cfg)
	}
	if ctx.Err() != nil && errors.Is(context.Cause(ctx), context.Canceled) && r.state != "done" {
		if canceled, _ := s.canceled(inv.id); !canceled {
			return // the server stops; the request stays and is answered after the restart
		}
		r.state, r.text = "canceled", ""
	}
	keep, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if err := s.finish(keep, inv, r, cfg, time.Since(began)); err != nil {
		s.log.Error("store an answer", "invocation", inv.id, "error", err)
	}
	s.live.Publish(inv.conversation, Live{InvocationID: inv.id, Done: true})
	if s.Observe != nil && inv.in.Command != lateFiles {
		s.Observe(inv.in.Platform, r.state, r.used, time.Since(began))
	}
}

func (s *Service) canceled(id string) (bool, error) {
	var state string
	err := s.st.Read().QueryRowContext(context.Background(), `SELECT state FROM invocations WHERE id = ?`, id).Scan(&state)
	return state == "canceled", err
}

func (s *Service) finish(ctx context.Context, inv invocation, r reply, cfg settings.AssistantValues, took time.Duration) error {
	ctx = who(ctx, inv.in)
	text := clean(r.text, cfg.MaxAnswerChars)
	if r.left != "" && text != "" {
		text += "\n\n" + secret.RemoveString(r.left)
	}
	return s.st.Tx(ctx, "chat.finish", func(tx *sqlitedb.Tx) error {
		reason := ""
		if r.err != nil {
			reason = r.err.Error()
			reason = clean(reason, 500)
			s.log.Warn("a request had no proper answer", "invocation", inv.id, "error", reason)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE invocations SET state = ?, answer = ?, error = ?, history_note = ?, model = ?, turns = ?, input_tokens = ?, output_tokens = ?, cost_usd = ?,
			duration_ms = ?, finished_at = ? WHERE id = ?`, r.state, text, reason, r.note, r.used.Model, r.used.Turns, r.used.InputTokens, r.used.OutputTokens, r.used.CostUSD,
			took.Milliseconds(), tx.NowMillis(), inv.id); err != nil {
			return err
		}
		if r.asked {
			// Who asked and what it cost, but not what was said.
			action := "answered"
			if r.state != "done" {
				action = r.state
			}
			if err := s.st.Record(ctx, tx, store.Change{Kind: "inquiry", Action: action, ID: inv.id, Name: inv.in.Platform,
				Details: map[string]any{"space": r.space, "model": r.used.Model, "turns": r.used.Turns, "cost_usd": r.used.CostUSD},
				Event:   map[string]any{"id": inv.id, "space_id": r.space, "platform": inv.in.Platform}}); err != nil {
				return err
			}
		}
		if text != "" {
			if err := saveMessage(ctx, tx, inv.conversation, "answer", Message{ID: "answer:" + inv.id, AuthorName: "SpaceMate", Kind: Assistant, Text: text, ReplyTo: inv.in.Message.ID, At: tx.Now()}); err != nil {
				return err
			}
			if inv.in.Platform != Web {
				inv.in.To.Choices = r.choices
				if err := s.enqueue(ctx, tx, outgoing{Key: "answer:" + inv.id, Platform: inv.in.Platform, Kind: "answer", Conversation: inv.conversation, To: inv.in.To, Body: text}); err != nil {
					return err
				}
			}
		}
		if err := s.offer(ctx, tx, inv); err != nil {
			return err
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "conversation", Action: "update", ID: inv.conversation})
	})
}

// clean removes what looks like a credential, whoever wrote it, and cuts text
// that is too long.
func clean(text string, limit int) string {
	text = strings.TrimSpace(secret.RemoveString(text))
	if utf8.RuneCountInString(text) > limit {
		text = string([]rune(text)[:limit]) + "\n\n… (cut: the answer was too long)"
	}
	return text
}

// place is where a request is answered from.
type place struct {
	scope  spaces.Scope
	space  spaces.Space
	access spaces.Access
	ok     bool
	why    string // what to say when there is no place
}

// find decides which space a request is about, never from its words: a
// channel's space is fixed, and a private conversation has the one its person
// chose.
func (s *Service) find(ctx context.Context, inv invocation) (p place, identity spaces.Identity, err error) {
	in, q := inv.in, s.st.Read()
	if in.Platform != Web {
		if identity, err = s.known(ctx, q, in.Person); err != nil {
			return p, identity, err
		}
	}
	switch {
	case in.Platform == Web:
		p.scope = s.spaces.Direct(in.Actor, in.SpaceID)
	case !in.Private:
		b, ok, err := s.spaces.Resolve(ctx, q, in.Platform, in.Installation, in.ChannelID, in.TopicID)
		if err != nil {
			return p, identity, err
		}
		if !ok {
			p.why = "This channel is not connected to a space yet. An administrator can connect it in SpaceMate under Settings, Channels."
			return p, identity, nil
		}
		p.scope = s.spaces.Through(identity.Actor(), in.Person.Foreign, b.SpaceID, b.ID)
	default:
		space, err := s.privateSpace(ctx, identity)
		if err != nil {
			return p, identity, err
		}
		if space == "" {
			p.why = "Which space is this about? Choose one with the command space, such as `space orbit`; `spaces` lists yours."
			if identity.UserID == "" {
				p.why = "I do not know who you are in SpaceMate yet. Make a code in the web application under Settings, Chat accounts, and send me `link` and the code here."
			}
			return p, identity, nil
		}
		p.scope = s.spaces.Direct(identity.Actor(), space)
	}
	p.space, p.access, err = p.scope.Look(ctx, q)
	if apperr.CodeOf(err) == apperr.CodeNotFound {
		err = nil
	}
	if err != nil {
		return p, identity, err
	}
	if p.ok = p.access.Read || p.access.Own || p.access.Propose; !p.ok {
		p.why = "You do not take part in this space. A space manager can add you in SpaceMate."
		if in.Platform != Web && !in.Private {
			p.why = "You cannot use SpaceMate in this channel. If you have an account, link it: make a code under Settings, Chat accounts, and send it to me in a direct message."
		}
	}
	return p, identity, nil
}

func (s *Service) privateSpace(ctx context.Context, i spaces.Identity) (string, error) {
	list, err := s.spaces.For(ctx, i.Actor())
	if err != nil {
		return "", err
	}
	for _, sp := range list {
		if sp.ID == i.ActiveSpace {
			return sp.ID, nil
		}
	}
	if len(list) == 1 {
		return list[0].ID, nil
	}
	return "", nil
}

// who makes the person of a request the actor of what it changes.
func who(ctx context.Context, in Incoming) context.Context {
	if in.Platform == Web {
		return store.WithActor(ctx, audit.Actor{Kind: audit.KindUser, ID: in.Actor.UserID, Name: in.Actor.Name, Via: "chat"})
	}
	return store.WithActor(ctx, audit.Actor{Kind: in.Platform, ID: in.Person.ExternalID, Name: in.Person.Name, Via: "chat"})
}

func (s *Service) answer(ctx context.Context, inv invocation, cfg settings.AssistantValues) reply {
	in := inv.in
	ctx = who(ctx, in)
	p, person, err := s.find(ctx, inv)
	if err != nil {
		return reply{text: "I could not look up this conversation. Please try again.", state: "failed", err: err}
	}
	// Who may not use SpaceMate here heard that, and how to link an account,
	// when they mentioned it: not again for everything they write after.
	if in.Untagged && !p.ok {
		return reply{state: "done"}
	}
	// It was a request when it was written, but a second person has written in
	// the thread while it waited.
	if in.Untagged {
		shared, _, err := s.readState(ctx, inv.conversation)
		if err != nil {
			return reply{text: "I could not look up this conversation. Please try again.", state: "failed", err: err}
		}
		if shared {
			return reply{state: "done"}
		}
	}
	if in.Command == limited {
		return said("You or this space asked a lot in the last hour. Please try again later.")
	}
	if in.Command == lateFiles {
		if p.ok {
			s.take(ctx, in.Platform, s.ofRequest(ctx, inv), nil)
		}
		return reply{state: "done"}
	}
	if p.ok {
		// Also for a command: its answer may tell something of the space.
		if _, err := s.st.Write().ExecContext(ctx, `UPDATE invocations SET about_space = ? WHERE id = ?`, p.space.ID, inv.id); err != nil {
			return reply{text: "I could not look up this conversation. Please try again.", state: "failed", err: err}
		}
	}
	if in.Command != "" && in.Command != FromMessage {
		if r, ok := s.command(ctx, inv, p, person); ok {
			return r
		}
	}
	if !p.ok {
		return said("%s", p.why)
	}
	if in.Command == FromMessage && (p.access.Level == spaces.Disabled || !cfg.Enabled || s.runtime == nil) {
		return s.quickTask(ctx, inv, p)
	}
	if p.access.Level == spaces.Disabled {
		return s.fallback(ctx, p, in, "The assistant is not available to you here.")
	}
	if !cfg.Enabled || s.runtime == nil {
		return s.fallback(ctx, p, in, "The assistant is turned off.")
	}
	if pf := s.platforms[in.Platform]; pf != nil {
		pf.Working(ctx, in)
	}
	began := time.Now()
	h := s.history(ctx, inv, payer(p.scope.Actor))
	if h.Messages, err = s.aboutSpace(ctx, inv, p.space.ID, h.Messages); err != nil {
		return reply{text: "I could not look up this conversation. Please try again.", state: "failed", err: err}
	}
	left := s.withFiles(ctx, inv, &h, began)
	r := s.converse(ctx, inv, cfg, p, h)
	r.asked, r.space, r.left = true, p.space.ID, left
	return r
}

// history reads the discussion and stores it as context. pays is whose limit the
// files in it count for.
func (s *Service) history(ctx context.Context, inv invocation, pays string) History {
	in := inv.in
	if in.Alone {
		return History{Messages: append(slices.Clone(in.Supplied), in.Message)}
	}
	if r, ok := s.platforms[in.Platform].(Reader); ok {
		h, err := r.History(ctx, in)
		if in.Private {
			h.Messages = s.sinceNew(ctx, inv.conversation, h.Messages)
		}
		if err != nil {
			h.Missing = "the earlier messages could not be read: " + clean(err.Error(), 200)
		}
		if len(h.Messages) == 0 {
			h.Messages = []Message{in.Message}
		}
		if err := s.storeContext(ctx, inv.conversation, in.Platform, pays, h); err != nil {
			s.log.Error("store the context of a request", "invocation", inv.id, "error", err)
		}
		return h
	}
	// What was said to SpaceMate and what it answered is here.
	rows, err := s.st.Read().QueryContext(ctx, `SELECT external_id, author_id, author_name, author_kind, content, reply_to, sent_at FROM conversation_messages WHERE conversation_id = ?1
		AND seq > coalesce((SELECT max(seq) FROM conversation_messages WHERE conversation_id = ?1 AND kind = 'notice' AND external_id LIKE 'new:%'), 0)
		AND seq <= (SELECT seq FROM conversation_messages WHERE conversation_id = ?1 AND external_id = ?2) AND kind <> 'notice' AND (?3 = 0 OR sent_at > ?3) ORDER BY seq`,
		inv.conversation, in.Message.ID, since(in))
	list, err := store.Collect(rows, err, func(r *sql.Rows) (m Message, err error) {
		var at int64
		err = r.Scan(&m.ID, &m.AuthorID, &m.AuthorName, &m.Kind, &m.Text, &m.ReplyTo, &at)
		m.At = sqlitedb.FromMillis(at)
		return m, err
	})
	h := History{Messages: list}
	if err != nil {
		h = History{Missing: "the earlier messages could not be read"}
	}
	known := map[string]bool{}
	for _, m := range h.Messages {
		known[m.ID] = true
	}
	for _, m := range in.Supplied {
		if !known[m.ID] {
			h.Messages = append([]Message{m}, h.Messages...)
		}
	}
	if !known[in.Message.ID] {
		h.Messages = append(h.Messages, in.Message)
	}
	return h
}

// sinceNew leaves out what was said before the person started again.
func (s *Service) sinceNew(ctx context.Context, conversation string, list []Message) []Message {
	var at int64
	if err := s.st.Read().QueryRowContext(ctx, `SELECT coalesce(max(sent_at), 0) FROM conversation_messages WHERE conversation_id = ? AND external_id LIKE 'new:%'`, conversation).Scan(&at); err != nil || at == 0 {
		return list
	}
	return slices.DeleteFunc(list, func(m Message) bool { return m.At.UnixMilli() < at })
}

func since(in Incoming) int64 {
	if in.Platform == Web {
		return 0
	}
	return in.Message.At.Add(-rolling).UnixMilli()
}

// storeContext keeps what was read, and forgets what was deleted there.
func (s *Service) storeContext(ctx context.Context, conversation, platform, pays string, h History) error {
	return s.st.Tx(ctx, "chat.context", func(tx *sqlitedb.Tx) error {
		if h.Shared {
			if _, err := tx.ExecContext(ctx, `UPDATE conversations SET shared = 1 WHERE id = ? AND private = 0`, conversation); err != nil {
				return err
			}
		}
		ids := []string{}
		for _, m := range h.Messages {
			if err := saveMessage(ctx, tx, conversation, "context", m); err != nil {
				return err
			}
			if err := announce(ctx, tx, conversation, platform, pays, m); err != nil {
				return err
			}
			ids = append(ids, m.ID)
		}
		if h.Missing != "" {
			return nil
		}
		// A request that waits may be about a message this one does not see,
		// such as a shortcut on a later one: it stays.
		rows, err := tx.QueryContext(ctx, `SELECT request FROM invocations WHERE conversation_id = ? AND state = 'queued'`, conversation)
		waiting, err := store.Collect(rows, err, func(r *sql.Rows) (in string, err error) { err = r.Scan(&in); return in, err })
		if err != nil {
			return err
		}
		for _, raw := range waiting {
			var in Incoming
			if err := json.Unmarshal([]byte(raw), &in); err != nil {
				return err
			}
			ids = append(ids, asked(in)...)
		}
		list, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM conversation_messages WHERE conversation_id = ? AND kind = 'context' AND external_id NOT IN (SELECT value FROM json_each(?))`, conversation, string(list))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return files.Sweep(ctx, tx)
	})
}

func (s *Service) converse(ctx context.Context, inv invocation, cfg settings.AssistantValues, p place, h History) reply {
	sess, err := s.session(ctx, inv, p, h)
	if err != nil {
		return reply{text: "I could not look up this conversation. Please try again.", state: "failed", err: err}
	}
	images, shown := s.pictures(ctx, inv.in, h)
	sess.shown = shown
	prompt, note, spent := s.prompt(ctx, inv, cfg, h, shown)
	if note != "" {
		sess.incomplete = note
	}
	if err := sess.mayAsk(ctx); err != nil {
		return reply{text: "I could not look up this conversation. Please try again.", state: "failed", err: err}
	}
	a, err := s.think(ctx, cfg, Job{System: system(cfg, p, sess, inv.in, time.Now().In(s.zone(ctx))), Prompt: prompt, Images: images, Tools: sess.server(), OnText: func(d string) {
		s.live.Publish(inv.conversation, Live{InvocationID: inv.id, Delta: d})
	}})
	a.CostUSD += spent.CostUSD
	a.InputTokens += spent.InputTokens
	a.OutputTokens += spent.OutputTokens
	if err == nil && strings.TrimSpace(a.Text) == "" {
		err = errors.New("the assistant said nothing")
	}
	if err != nil {
		why := "I cannot answer right now."
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			why = "This took too long, so I stopped."
		}
		var not *NotReady
		if errors.As(err, &not) {
			why = not.Say
		}
		// What was proposed before the failure exists: say so.
		keep, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		r := s.fallback(keep, p, inv.in, why)
		if made := sess.madeText(keep); made != "" {
			r.text = why + "\n\n" + made
		}
		r.state, r.err, r.note, r.used = "failed", err, note, a
		return r
	}
	text := clean(a.Text, cfg.MaxAnswerChars)
	return reply{text: text + sess.footer(ctx, text), state: "done", note: note, used: a}
}

func hash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// cancel stops the requests of a conversation that are not answered yet, and its
// questions to the project's space.
func (s *Service) cancel(ctx context.Context, conversation, except string) (int, error) {
	var ids []string
	err := s.st.Tx(ctx, "chat.cancel", func(tx *sqlitedb.Tx) error {
		rows, err := tx.QueryContext(ctx, `UPDATE invocations SET state = 'canceled', finished_at = ? WHERE conversation_id = ? AND id <> ? AND state IN ('queued', 'running') RETURNING id`,
			tx.NowMillis(), conversation, except)
		ids, err = store.Collect(rows, err, func(r *sql.Rows) (id string, err error) { err = r.Scan(&id); return id, err })
		if err != nil {
			return err
		}
		// Also what a project's space was asked, whose answer nobody wants now.
		return s.stopQuestions(ctx, tx, conversation)
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if stop := s.running[id]; stop != nil {
			stop()
		}
	}
	return len(ids), err
}

// cancelQuestions cancels only what a conversation asked a project's space.
func (s *Service) cancelQuestions(ctx context.Context, conversation string) error {
	return s.st.Tx(ctx, "question.cancel", func(tx *sqlitedb.Tx) error { return s.stopQuestions(ctx, tx, conversation) })
}

func (s *Service) stopQuestions(ctx context.Context, tx *sqlitedb.Tx, conversation string) error {
	rows, err := tx.QueryContext(ctx, `UPDATE space_questions SET state = 'canceling', next_attempt_at = 0 WHERE conversation_id = ? AND state IN ('approval', 'asking', 'waiting') RETURNING id`, conversation)
	ids, err := store.Collect(rows, err, func(r *sql.Rows) (id string, err error) { err = r.Scan(&id); return id, err })
	if err != nil {
		return err
	}
	// An answer above may still say that one comes here.
	if len(ids) > 0 {
		if err := saveMessage(ctx, tx, conversation, "notice", Message{ID: questionKey + ids[0] + ":canceled", AuthorName: "SpaceMate", Kind: Assistant, Text: "The question to the project's space was canceled, so no answer comes from it.", At: tx.Now()}); err != nil {
			return err
		}
	}
	tx.AfterCommit(func() { kick(s.wakeQuestions) })
	return s.st.Notify(ctx, tx, store.Change{Kind: "conversation", Action: "update", ID: conversation})
}

type outgoing struct {
	Key, Platform, Kind, Conversation, TaskID string
	To                                        Destination
	Body                                      string
}

func (s *Service) enqueue(ctx context.Context, tx *sqlitedb.Tx, o outgoing) error {
	id, err := ulid.NewPrefixed("out")
	if err != nil {
		return err
	}
	to, err := json.Marshal(o.To)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO outgoing_messages (id, seq, dedupe_key, platform, kind, conversation_id, task_id, destination, body, state, next_attempt_at, created_at)
		VALUES (?, (SELECT coalesce(max(seq), 0) + 1 FROM outgoing_messages), ?, ?, ?, nullif(?, ''), nullif(?, ''), ?, ?, 'pending', ?, ?) ON CONFLICT (dedupe_key) DO NOTHING`,
		id, o.Key, o.Platform, o.Kind, o.Conversation, o.TaskID, string(to), o.Body, tx.NowMillis(), tx.NowMillis())
	tx.AfterCommit(func() {
		kick(s.wakeSender)
		kick(s.wakeShares)
	})
	return err
}

const (
	sendFor     = 24 * time.Hour
	maxSendWait = 5 * time.Minute
)

// SendAll sends messages until ctx ends. A message that was being sent when
// the server stopped is sent again: twice is better than never. Only a release
// waits for a person then.
func (s *Service) SendAll(ctx context.Context) {
	if err := s.st.Tx(ctx, "chat.resend", func(tx *sqlitedb.Tx) error {
		rows, err := tx.QueryContext(ctx, `UPDATE outgoing_messages SET state = 'failed' WHERE state = 'sending' AND dedupe_key LIKE 'release:%' RETURNING dedupe_key`)
		keys, err := store.Collect(rows, err, func(r *sql.Rows) (k string, err error) { err = r.Scan(&k); return k, err })
		if err != nil {
			return err
		}
		for _, k := range keys {
			if err := s.board.Posted(ctx, tx, k, board.Unclear, "The server stopped while it was posting this."); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE outgoing_messages SET state = 'pending' WHERE state = 'sending' AND dedupe_key NOT LIKE 'share:%'`)
		return err
	}); err != nil && ctx.Err() == nil {
		s.log.Error("recover messages", "error", err)
	}
	for ctx.Err() == nil {
		sent, err := s.SendNext(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("send a message", "error", err)
		}
		if sent && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-s.wakeSender:
		case <-time.After(s.nextSend(ctx)):
		}
	}
}

// nextSend is how long until a message is due again.
func (s *Service) nextSend(ctx context.Context) time.Duration {
	var at sql.NullInt64
	if err := s.st.Read().QueryRowContext(ctx, `SELECT min(next_attempt_at) FROM outgoing_messages WHERE state = 'pending' AND dedupe_key NOT LIKE 'share:%'`).Scan(&at); err != nil || !at.Valid {
		return idle
	}
	return min(idle, max(100*time.Millisecond, time.Until(sqlitedb.FromMillis(at.Int64))))
}

// SendNext sends the message that is due longest and reports whether there
// was one. Releases with files are for ShareAll.
func (s *Service) SendNext(ctx context.Context) (bool, error) {
	var id, platform, to, body, conversation, key string
	var attempts int
	var created int64
	err := s.st.Tx(ctx, "chat.take", func(tx *sqlitedb.Tx) error {
		return tx.QueryRowContext(ctx, `UPDATE outgoing_messages SET state = 'sending', attempts = attempts + 1 WHERE id = (SELECT id FROM outgoing_messages WHERE state = 'pending' AND next_attempt_at <= ? AND dedupe_key NOT LIKE 'share:%'
			ORDER BY seq LIMIT 1) RETURNING id, platform, destination, body, coalesce(conversation_id, ''), dedupe_key, attempts, created_at`, tx.NowMillis()).
			Scan(&id, &platform, &to, &body, &conversation, &key, &attempts, &created)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var dest Destination
	if err := json.Unmarshal([]byte(to), &dest); err != nil {
		return true, err
	}
	var external, stopped string
	pf := s.platforms[platform]
	release := strings.HasPrefix(key, releaseKey)
	if release {
		// It may have waited: a reviewer allowed one place, which must still
		// be the one and still be allowed.
		if stopped, err = s.board.MayPost(ctx, s.st.Read(), key); err != nil {
			err = RetryError{Err: err}
		}
	}
	question := strings.HasPrefix(key, questionKey)
	if question {
		if body, stopped, err = s.mayTell(ctx, key, body); err != nil {
			err = RetryError{Err: err}
		}
	}
	switch {
	case err != nil:
	case stopped != "":
		err = PermanentError{errors.New(stopped)}
	case pf == nil:
		err = PermanentError{errors.New("the platform is not there")}
	default:
		one, cancel := context.WithTimeout(ctx, 30*time.Second)
		external, err = pf.Send(one, dest, body)
		cancel()
	}
	if ctx.Err() != nil && err != nil {
		return true, nil // sent again after the restart
	}
	state, wait, reason := "sent", time.Duration(0), ""
	how := board.Posted
	if err != nil {
		reason = clean(err.Error(), 500)
		state, wait = "pending", min(maxSendWait, time.Second<<min(attempts, 9))
		var retry RetryError
		if errors.As(err, &retry) {
			wait = max(wait, retry.After)
		}
		var permanent PermanentError
		if errors.As(err, &permanent) {
			state = "failed"
		} else if time.Since(sqlitedb.FromMillis(created)) > sendFor {
			state = "dropped"
		}
		how = map[string]string{"pending": board.Waiting}[state]
		if how == "" {
			how = board.Failed
		}
		if release && !notSent(err, external) {
			state, how = "failed", board.Unclear
		}
		if stopped != "" {
			state, how, reason = "dropped", board.NotPosted, stopped
		}
		s.log.Warn("a message was not sent", "platform", platform, "state", state, "error", reason)
	}
	keep, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return true, s.st.Tx(keep, "chat.sent", func(tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(keep, `UPDATE outgoing_messages SET state = ?, next_attempt_at = ?, last_error = ?, external_id = ?, sent_at = CASE WHEN ? = 'sent' THEN ? END WHERE id = ?`,
			state, tx.Now().Add(wait).UnixMilli(), reason, external, state, tx.NowMillis(), id); err != nil {
			return err
		}
		if release {
			if err := s.board.Posted(keep, tx, key, how, reason); err != nil {
				return err
			}
			// A text posted again without its files, because none could go.
			if how == board.Posted {
				if err := s.sayMissing(keep, tx, id); err != nil {
					return err
				}
			}
		}
		if question {
			if err := s.told(keep, tx, key, platform, dest, external, state); err != nil {
				return err
			}
		}
		if state == "sent" && external != "" && conversation != "" {
			// The platform will show the answer again when the thread is read.
			_, err := tx.ExecContext(keep, `UPDATE OR IGNORE conversation_messages SET external_id = ? WHERE conversation_id = ? AND external_id = ?`, external, conversation, key)
			return err
		}
		return nil
	})
}

// notSent reports whether a message that failed certainly was not posted, not
// even a part of it.
func notSent(err error, external string) bool {
	var retry RetryError
	var permanent PermanentError
	return external == "" && (errors.As(err, &retry) || errors.As(err, &permanent) || spaceman.NotSent(err))
}
