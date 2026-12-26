package chat

import (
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
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Notification tells somebody about a task.
type Notification struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text"`
	TaskKey   string    `json:"task_key"`
	SpaceSlug string    `json:"space_slug"`
	Read      bool      `json:"read"`
	CreatedAt time.Time `json:"created_at"`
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
	case "delivery_failed":
		toReviewers = true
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
		return s.tellThread(ctx, tx, c, t, sp, identity, text)
	}
	return nil
}

func (s *Service) words(ctx context.Context, tx *sqlitedb.Tx, action string, t board.Task) (string, error) {
	name := fmt.Sprintf("[%s](%s) %s", t.Key, s.board.Link(t), t.Title)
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

// tellThread answers where the task was requested, if the requester may still
// hear about it there.
func (s *Service) tellThread(ctx context.Context, tx *sqlitedb.Tx, c store.Change, t board.Task, sp spaces.Space, identity, text string) error {
	var request string
	err := tx.QueryRowContext(ctx, `SELECT request FROM invocations WHERE conversation_id = ? AND requester = ? ORDER BY seq DESC LIMIT 1`, t.ConversationID(), identity).Scan(&request)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var in Incoming
	if err := json.Unmarshal([]byte(request), &in); err != nil {
		return err
	}
	to := in.To
	if in.Private {
		who, err := s.spaces.Identity(ctx, tx, identity)
		if err != nil {
			return err
		}
		if _, acc, err := s.spaces.Direct(who.Actor(), sp.ID).Look(ctx, tx); err != nil || !acc.Read && !acc.Own {
			return err
		}
	} else {
		b, ok, err := s.spaces.Resolve(ctx, tx, in.Platform, in.Installation, in.ChannelID, in.TopicID)
		if err != nil || !ok || !b.Enabled || !b.Notify || b.SpaceID != sp.ID {
			return err
		}
	}
	if to.Ephemeral { // asked with a slash command: nobody else saw it
		to = Destination{Installation: to.Installation, ChannelID: to.MentionID, MentionID: to.MentionID, MentionName: to.MentionName, Private: true}
	}
	to.ReplyTo = ""
	return s.enqueue(ctx, tx, outgoing{Key: "task:" + t.ID + ":" + c.Action + ":" + strconv.FormatInt(t.Version, 10), Platform: in.Platform, Kind: "notice",
		Conversation: t.ConversationID(), TaskID: t.ID, To: to, Body: strings.TrimSpace(text)})
}

// Notifications lists the newest of a person.
func (s *Service) notifications(ctx context.Context, user string) ([]Notification, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT n.id, n.kind, n.text, t.task_key, s.slug, n.read_at IS NOT NULL, n.created_at, s.id FROM notifications n JOIN tasks t ON t.id = n.task_id
		JOIN spaces s ON s.id = t.space_id WHERE n.user_id = ? ORDER BY n.created_at DESC, n.id DESC LIMIT 100`, user)
	type row struct {
		Notification
		space string
	}
	list, err := store.Collect(rows, err, func(r *sql.Rows) (x row, err error) {
		var at int64
		err = r.Scan(&x.ID, &x.Kind, &x.Text, &x.TaskKey, &x.SpaceSlug, &x.Read, &at, &x.space)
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
