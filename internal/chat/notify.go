package chat

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Notification tells somebody about a task, or about an answer in a
// conversation.
type Notification struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	TaskKey string `json:"task_key" doc:"Empty when it is about a conversation"`
	// ConversationID is set when it is about an answer that came later.
	ConversationID string    `json:"conversation_id" doc:"Empty when it is about a task"`
	SpaceSlug      string    `json:"space_slug"`
	Read           bool      `json:"read"`
	CreatedAt      time.Time `json:"created_at"`
}

// recorded hears of every change, in its transaction, and tells whom it
// concerns: nobody misses a decision because the server stopped after it.
func (s *Service) recorded(ctx context.Context, tx *sqlitedb.Tx, c store.Change) error {
	if c.Kind != "task" {
		return nil
	}
	var toReviewers, toRequester, inChat bool
	switch c.Action {
	case "create":
		toReviewers = true
	case "delivery_failed", "release_failed", "release_incomplete":
		toReviewers = true
	case "released": // the thread hears it from Post
		toRequester = true
	case "commented":
		toReviewers, toRequester = true, true
	case "information_requested", "approved", "rejected", "duplicate", "delivered", "completed", "moved":
		toRequester, inChat = true, true
	default:
		return nil
	}
	t, err := s.board.Find(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	sp, err := s.spaces.Get(ctx, tx, t.SpaceID)
	if err != nil {
		return err
	}
	n := sp.Notifications
	if on, listed := map[string]bool{"create": n.Created, "information_requested": n.Question, "approved": n.Approved, "rejected": n.Rejected, "duplicate": n.Rejected,
		"delivered": n.Delivered, "completed": n.Completed}[c.Action]; listed && !on {
		return nil
	}
	text, err := s.words(ctx, tx, c.Action, t)
	if err != nil {
		return err
	}
	actor, _ := audit.ActorFrom(ctx)
	told := map[string]bool{"": true, actor.ID: true}
	tell := func(user string) error {
		if told[user] {
			return nil
		}
		told[user] = true
		id, err := ulid.NewPrefixed("ntf")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO notifications (id, user_id, kind, task_id, text, created_at) VALUES (?, ?, ?, ?, ?, ?)`, id, user, c.Action, t.ID, text, tx.NowMillis()); err != nil {
			return err
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "notification", Action: "create", ID: id})
	}
	user, identity := t.Requester()
	if toRequester {
		if err := tell(user); err != nil {
			return err
		}
	}
	if toReviewers {
		rows, err := tx.QueryContext(ctx, `SELECT user_id FROM space_members WHERE space_id = ? AND role = 'manager'`, sp.ID)
		list, err := store.Collect(rows, err, func(r *sql.Rows) (id string, err error) { err = r.Scan(&id); return id, err })
		if err != nil {
			return err
		}
		for _, u := range list {
			if err := tell(u); err != nil {
				return err
			}
		}
	}
	if inChat && identity != "" && t.ConversationID() != "" {
		return s.tellThread(ctx, tx, c, t, sp, text)
	}
	return nil
}

func (s *Service) words(ctx context.Context, tx *sqlitedb.Tx, action string, t board.Task) (string, error) {
	name := s.named(t)
	var comment string
	if action == "information_requested" || action == "rejected" {
		err := tx.QueryRowContext(ctx, `SELECT comment FROM task_reviews WHERE task_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, t.ID).Scan(&comment)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	switch action {
	case "create":
		return "New proposal: " + name, nil
	case "commented":
		return "New comment on " + name, nil
	case "delivery_failed":
		return "SpaceMan may not have got " + name + ". Please look at it.", nil
	case "release_failed":
		return "The requester may not have been told what came of " + name + ". Please look at it.", nil
	case "release_incomplete":
		return "Not every file of what came of " + name + " could be posted. Please look at it.", nil
	case "released":
		return "There is a result of " + name, nil
	case "information_requested":
		return "A question about " + name + ":\n\n" + comment, nil
	case "approved":
		return "Approved: " + name + ". It is on its way to SpaceMan.", nil
	case "rejected":
		if comment != "" {
			return "Declined: " + name + "\n\n" + comment, nil
		}
		return "Declined: " + name, nil
	case "duplicate":
		return "Closed: " + name + ". " + t.DuplicateOf + " asks for the same.", nil
	case "delivered":
		return "SpaceMan has " + name + " in its inbox.", nil
	case "completed":
		return "Done: " + name, nil
	case "moved":
		return "Moved to " + t.SpaceName + ": " + name, nil
	}
	return name, nil
}

// origin is where a task was requested. why says in words why its requester
// cannot be told there; then nothing else is set.
type origin struct {
	in    Incoming
	to    Destination
	where string // in words, with who can read it
	why   string
}

// spot is where somebody wrote in a chat, and whether it still belongs to the
// space they wrote about.
type spot struct {
	// scope is what they may do there now.
	scope   spaces.Scope
	binding spaces.Binding
	to      Destination
	// gone says in words why the place is not one of the space any more.
	gone string
}

// spot looks up the place of a request in a chat.
func (s *Service) spot(ctx context.Context, q settings.Querier, in Incoming, spaceID string) (at spot, err error) {
	if in.Platform == Web {
		return spot{scope: s.spaces.Direct(in.Actor, spaceID)}, nil
	}
	who, err := s.known(ctx, q, in.Person)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return at, err
	}
	at.to = in.To
	if in.Private {
		at.scope = s.spaces.Direct(who.Actor(), spaceID)
	} else {
		b, ok, err := s.spaces.Resolve(ctx, q, in.Platform, in.Installation, in.ChannelID, in.TopicID)
		switch {
		case err != nil:
			return at, err
		case !ok || b.SpaceID != spaceID:
			at.gone = "The channel where it was asked for does not belong to this space any more."
			return at, nil
		case !b.Enabled:
			at.gone = "The channel where it was asked for is turned off under Settings, Channels."
			return at, nil
		}
		at.binding, at.scope = b, s.spaces.Through(who.Actor(), in.Person.Foreign, spaceID, b.ID)
	}
	if to := at.to; to.Ephemeral { // asked with a slash command: nobody else saw it
		at.to = Destination{Installation: to.Installation, ChannelID: to.MentionID, MentionID: to.MentionID, MentionName: to.MentionName, Private: true}
	}
	at.to.ReplyTo = ""
	return at, nil
}

// known returns the identity of a person who wrote before.
func (s *Service) known(ctx context.Context, q settings.Querier, p spaces.Person) (spaces.Identity, error) {
	var id string
	if err := q.QueryRowContext(ctx, `SELECT id FROM external_identities WHERE platform = ? AND installation = ? AND external_id = ?`, p.Platform, p.Installation, p.ExternalID).Scan(&id); err != nil {
		return spaces.Identity{}, err
	}
	return s.spaces.Identity(ctx, q, id)
}

// origin finds where the task was requested, if the requester may still hear
// about it there.
func (s *Service) origin(ctx context.Context, q settings.Querier, t board.Task, sp spaces.Space) (o origin, err error) {
	no := func(why string) (origin, error) { return origin{why: why}, nil }
	user, identity := t.Requester()
	if t.ConversationID() == "" {
		var moved bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM task_reviews WHERE task_id = ? AND decision = 'moved')`, t.ID).Scan(&moved); err != nil {
			return o, err
		}
		if moved {
			return no("The task was moved here from another space. The place where it was asked for belongs to that one.")
		}
		return no("The task was not asked for in a chat.")
	}
	var platform string
	err = q.QueryRowContext(ctx, `SELECT platform FROM conversations WHERE id = ?`, t.ConversationID()).Scan(&platform)
	if errors.Is(err, sql.ErrNoRows) {
		return no("The conversation in which it was asked for was deleted.")
	}
	if err != nil {
		return o, err
	}
	const mayNot = "The requester may not see this task any more."
	if platform == Web {
		if _, acc, err := s.spaces.Direct(spaces.Actor{UserID: user}, sp.ID).Look(ctx, q); err != nil {
			return o, err
		} else if user == "" || !acc.Read {
			return no(mayNot)
		}
		return origin{in: Incoming{Platform: Web}, where: "The conversation of " + t.RequesterName + " in the web chat. Only they can read it."}, nil
	}
	var request string
	err = q.QueryRowContext(ctx, `SELECT request FROM invocations WHERE conversation_id = ? AND requester = ? ORDER BY seq DESC LIMIT 1`, t.ConversationID(), identity).Scan(&request)
	if errors.Is(err, sql.ErrNoRows) {
		return no("SpaceMate does not know any more where it was asked for.")
	}
	if err != nil {
		return o, err
	}
	in := Incoming{}
	if err := json.Unmarshal([]byte(request), &in); err != nil {
		return o, err
	}
	at, err := s.spot(ctx, q, in, sp.ID)
	if err != nil {
		return o, err
	}
	if at.gone != "" {
		return no(at.gone)
	}
	o.in, o.to = in, at.to
	name := names[in.Platform]
	direct := "A direct message to " + t.RequesterName + " in " + name + "."
	if in.Private {
		if _, acc, err := at.scope.Look(ctx, q); err != nil {
			return o, err
		} else if !acc.Read && !acc.Own {
			return no(mayNot)
		}
		o.where = direct
	} else {
		b := at.binding
		if !b.Notify {
			return no("The channel where it was asked for does not want notifications. That is set under Settings, Channels.")
		}
		channel := cmp.Or(b.Name, in.ChannelName, in.ChannelID)
		o.where = "The thread in " + channel + " in " + name + ". Everybody there can read it."
		if in.Platform == Telegram {
			o.where = channel + " in " + name + ". Everybody there can read it."
		}
	}
	if in.To.Ephemeral {
		o.where = direct
	}
	return o, nil
}

// tellThread answers where the task was requested, if the requester may still
// hear about it there.
func (s *Service) tellThread(ctx context.Context, tx *sqlitedb.Tx, c store.Change, t board.Task, sp spaces.Space, text string) error {
	o, err := s.origin(ctx, tx, t, sp)
	if err != nil || o.why != "" || o.in.Platform == Web {
		return err
	}
	return s.enqueue(ctx, tx, outgoing{Key: "task:" + t.ID + ":" + c.Action + ":" + strconv.FormatInt(t.Version, 10), Platform: o.in.Platform, Kind: "notice",
		Conversation: t.ConversationID(), TaskID: t.ID, To: o.to, Body: strings.TrimSpace(text)})
}

// Place says where a release of a task goes.
func (s *Service) Place(ctx context.Context, q settings.Querier, t board.Task) (board.Place, error) {
	sp, err := s.spaces.Get(ctx, q, t.SpaceID)
	if err != nil {
		return board.Place{}, err
	}
	o, err := s.origin(ctx, q, t, sp)
	p := board.Place{Where: o.where, Reason: o.why}
	if err == nil && o.why == "" {
		// What decides who reads it, and not names, which change.
		p.ID = hash(o.in.Platform, t.ConversationID(), o.to.Installation, o.to.ChannelID, o.to.TopicID, o.to.ThreadID, o.to.MentionID, strconv.FormatBool(o.to.Private))
	}
	return p, err
}

// releaseKey is how the keys of releases start. Such a message is never sent
// again by itself when it may have been posted.
const releaseKey = board.ReleaseKey

// Post says what came of a task where it was requested. With files the key is a
// board.ShareKey, and ShareAll sends it.
func (s *Service) Post(ctx context.Context, tx *sqlitedb.Tx, t board.Task, key, markdown string, fileIDs []string) (done bool, err error) {
	sp, err := s.spaces.Get(ctx, tx, t.SpaceID)
	if err != nil {
		return false, err
	}
	o, err := s.origin(ctx, tx, t, sp)
	if err != nil {
		return false, err
	}
	body := "What came of " + s.named(t) + ":\n\n" + markdown
	if o.in.Platform != Web {
		return false, s.enqueue(ctx, tx, outgoing{Key: key, Platform: o.in.Platform, Kind: "notice", Conversation: t.ConversationID(), TaskID: t.ID, To: o.to, Body: body})
	}
	if err := saveMessage(ctx, tx, t.ConversationID(), "notice", Message{ID: key, AuthorName: "SpaceMate", Kind: Assistant, Text: body, At: tx.Now()}); err != nil {
		return false, err
	}
	if len(fileIDs) > 0 {
		var seq int64
		if err := tx.QueryRowContext(ctx, `SELECT seq FROM conversation_messages WHERE conversation_id = ? AND external_id = ?`, t.ConversationID(), key).Scan(&seq); err != nil {
			return false, err
		}
		if err := files.Show(ctx, tx, seq, fileIDs); err != nil {
			return false, err
		}
	}
	return true, s.st.Notify(ctx, tx, store.Change{Kind: "conversation", Action: "update", ID: t.ConversationID()})
}

func (s *Service) named(t board.Task) string {
	return fmt.Sprintf("[%s](%s) %s", t.Key, s.board.Link(t), t.Title)
}

// Notifications lists the newest of a person.
func (s *Service) notifications(ctx context.Context, user string) ([]Notification, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT n.id, n.kind, n.text, coalesce(t.task_key, ''), coalesce(n.conversation_id, ''), s.slug, n.read_at IS NOT NULL, n.created_at, s.id FROM notifications n
		LEFT JOIN tasks t ON t.id = n.task_id LEFT JOIN conversations c ON c.id = n.conversation_id JOIN spaces s ON s.id = coalesce(t.space_id, c.space_id) WHERE n.user_id = ? ORDER BY n.created_at DESC, n.id DESC LIMIT 100`, user)
	type row struct {
		Notification
		space string
	}
	list, err := store.Collect(rows, err, func(r *sql.Rows) (x row, err error) {
		var at int64
		err = r.Scan(&x.ID, &x.Kind, &x.Text, &x.TaskKey, &x.ConversationID, &x.SpaceSlug, &x.Read, &at, &x.space)
		x.CreatedAt = sqlitedb.FromMillis(at)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	a, err := spaces.Caller(ctx)
	if err != nil {
		return nil, err
	}
	may, out := map[string]bool{}, []Notification{}
	for _, x := range list {
		ok, known := may[x.space]
		if !known {
			_, acc, err := s.spaces.Direct(a, x.space).Look(ctx, s.st.Read())
			if err != nil {
				return nil, err
			}
			ok = acc.Read
			may[x.space] = ok
		}
		if ok {
			out = append(out, x.Notification)
		}
	}
	return out, nil
}
