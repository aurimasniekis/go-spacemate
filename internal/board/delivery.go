package board

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

const (
	statePending    = "pending"
	stateDelivering = "delivering"
	stateDelivered  = "delivered"
	stateRetrying   = "retrying"
	stateUncertain  = "uncertain"
	stateFailed     = "failed"
)

const (
	// keyLifetime is how long the same idempotency key is certain to be
	// answered with the first item; SpaceMan keeps keys for 24 hours.
	keyLifetime = 23 * time.Hour
	// settle is how long to wait before looking for an item whose request
	// may still be running.
	settle = 30 * time.Second
	// clockSkew bounds how far SpaceMan's clock may be behind.
	clockSkew   = time.Hour
	idle        = 15 * time.Second
	maxWait     = 10 * time.Minute
	followFor   = 180 * 24 * time.Hour
	followBatch = 50
)

// Wake makes the delivery worker look for work now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Deliver sends approved tasks to SpaceMan until ctx ends.
func (s *Service) Deliver(ctx context.Context) {
	ctx = store.System(ctx, "delivery")
	// A delivery that was running when the server stopped may have arrived.
	if err := s.st.Tx(ctx, "delivery.recover", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE deliveries SET state = 'uncertain', next_attempt_at = ?, last_error = 'The server stopped while it was sending.' WHERE state = 'delivering'`,
			tx.Now().Add(settle).UnixMilli())
		return err
	}); err != nil && ctx.Err() == nil {
		s.log.Error("recover deliveries", "error", err)
	}
	for ctx.Err() == nil {
		worked, err := s.DeliverNext(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("deliver a task", "error", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-s.wake:
		case <-time.After(idle):
		}
	}
}

type delivery struct {
	id, taskID, space, correlation, credential string
	item                                       spaceman.NewInboxItem
	attempts                                   int
	first                                      time.Time
	uncertain                                  bool // an earlier attempt may have arrived
}

// outcome is what an attempt led to.
type outcome struct {
	state   string
	item    spaceman.InboxItem
	err     error
	wait    time.Duration
	admin   bool
	counted bool // a request was made
	cred    string
}

// DeliverNext makes one attempt at the delivery that is due longest and
// reports whether there was one.
func (s *Service) DeliverNext(ctx context.Context) (bool, error) {
	var d delivery
	found := false
	err := s.st.Tx(ctx, "delivery.claim", func(tx *sqlitedb.Tx) error {
		var state string
		var first sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT id, task_id, state, upstream_space, correlation_id, credential, title, body, urgency, attempts, first_attempt_at FROM deliveries
			WHERE state IN ('pending', 'retrying', 'uncertain') AND needs_admin = 0 AND next_attempt_at <= ? ORDER BY next_attempt_at, id LIMIT 1`, tx.NowMillis()).
			Scan(&d.id, &d.taskID, &state, &d.space, &d.correlation, &d.credential, &d.item.Title, &d.item.Body, &d.item.Urgency, &d.attempts, &first)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found, d.uncertain = true, state == stateUncertain
		d.first = tx.Now()
		if first.Valid {
			d.first = sqlitedb.FromMillis(first.Int64)
		}
		d.item.ContentType, d.item.CorrelationID = "text/markdown", d.correlation
		_, err = tx.ExecContext(ctx, `UPDATE deliveries SET state = 'delivering', first_attempt_at = coalesce(first_attempt_at, ?), updated_at = ? WHERE id = ?`, tx.NowMillis(), tx.NowMillis(), d.id)
		return err
	})
	if err != nil || !found {
		return false, err
	}
	out := s.attempt(ctx, d)
	// The result is kept even when the server is stopping.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return true, s.settle(ctx, d, out)
}

func (s *Service) attempt(ctx context.Context, d delivery) outcome {
	// again keeps what is known: whether an earlier attempt may have arrived.
	again := func(err error, counted bool) outcome {
		o := outcome{state: stateRetrying, err: err, wait: wait(d.attempts), counted: counted}
		if d.uncertain {
			o.state = stateUncertain
		}
		return o
	}
	c, err := s.spaces.SpaceMan(ctx, spaces.ForInbox)
	if err != nil {
		return again(err, false)
	}
	cred := c.Fingerprint()
	if d.uncertain {
		item, err := c.FindInboxItem(ctx, d.space, d.correlation, d.first.Add(-clockSkew))
		switch {
		case errors.Is(err, spaceman.ErrTooMany):
			return outcome{state: stateUncertain, err: err, admin: true, cred: d.credential}
		case err != nil:
			return again(err, false)
		case item != nil:
			return outcome{state: stateDelivered, item: *item, cred: cred}
		case d.credential != "" && d.credential != cred:
			return outcome{state: stateUncertain, admin: true, cred: d.credential,
				err: errors.New("the inbox token was replaced, and the new one cannot see what the old one sent")}
		case time.Since(d.first) > keyLifetime:
			return outcome{state: stateUncertain, admin: true, cred: d.credential,
				err: errors.New("SpaceMan shows no such item, but it is too late to send it again without risking a second one")}
		}
	}
	item, err := c.CreateInboxItem(ctx, d.space, d.correlation, d.item)
	status := spaceman.Status(err)
	switch {
	case err == nil:
		return outcome{state: stateDelivered, item: item, counted: true, cred: cred}
	case spaceman.NotSent(err):
		return again(err, true)
	case status == http.StatusTooManyRequests:
		o := again(err, true)
		var e *spaceman.Error
		if errors.As(err, &e) {
			o.wait = max(o.wait, min(e.RetryAfter, time.Hour))
		}
		return o
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		// Refused before anything happened; an administrator can repair it.
		return again(err, true)
	case status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusConflict:
		return outcome{state: stateFailed, err: err, counted: true, cred: cred}
	default:
		return outcome{state: stateUncertain, err: err, wait: max(settle, wait(d.attempts)), counted: true, cred: cred}
	}
}

func wait(attempts int) time.Duration {
	return min(maxWait, 5*time.Second<<min(attempts, 10))
}

func reason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "SpaceMan did not answer in time."
	case spaceman.NotSent(err):
		return "SpaceMan could not be reached."
	}
	msg := err.Error()
	return msg[:min(len(msg), 500)]
}

func (s *Service) settle(ctx context.Context, d delivery, o outcome) error {
	return s.st.Tx(ctx, "delivery.settle", func(tx *sqlitedb.Tx) error {
		attempts := d.attempts
		if o.counted || o.err != nil {
			attempts++
		}
		cred := o.cred
		if cred == "" {
			cred = d.credential
		}
		if _, err := tx.ExecContext(ctx, `UPDATE deliveries SET state = ?, attempts = ?, credential = ?, next_attempt_at = ?, needs_admin = ?, last_error = ?, updated_at = ? WHERE id = ?`,
			o.state, attempts, cred, tx.Now().Add(o.wait).UnixMilli(), o.admin, reason(o.err), tx.NowMillis(), d.id); err != nil {
			return err
		}
		switch {
		case o.state == stateDelivered:
			return s.delivered(ctx, tx, d.id, o.item, "SpaceMan")
		case o.state == stateFailed || o.admin:
			t, err := s.Find(ctx, tx, d.taskID)
			if err != nil {
				return err
			}
			said := "reports that SpaceMan refused this; a reviewer must look at it"
			if o.admin {
				said = "is not certain that SpaceMan got this; a reviewer must look at it"
			}
			return s.record(ctx, tx, "delivery_failed", t, "SpaceMate", said, map[string]any{"error": reason(o.err)})
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "task", Action: "update", ID: d.taskID})
	})
}

func (s *Service) delivered(ctx context.Context, tx *sqlitedb.Tx, id string, item spaceman.InboxItem, by string) error {
	var taskID string
	if err := tx.QueryRowContext(ctx, `UPDATE deliveries SET state = 'delivered', needs_admin = 0, last_error = '', inbox_item_id = ?, delivered_at = ?, upstream_state = 'received', checked_at = ?,
		updated_at = ? WHERE id = ? RETURNING task_id`, item.ID, tx.NowMillis(), tx.NowMillis(), tx.NowMillis(), id).Scan(&taskID); err != nil {
		return err
	}
	if err := reference(ctx, tx, id, "inbox_item", item.ID, item.Title, item.Status); err != nil {
		return err
	}
	t, err := s.set(ctx, tx, taskID, InSpaceMan)
	if err != nil {
		return err
	}
	said := "has this in its inbox"
	if by != "SpaceMan" {
		said = "confirmed that SpaceMan has this"
	}
	return s.record(ctx, tx, "delivered", t, by, said, map[string]any{"inbox_item_id": item.ID})
}

func reference(ctx context.Context, tx *sqlitedb.Tx, delivery, kind, id, title, status string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO upstream_references (delivery_id, kind, ref_id, title, status, checked_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (delivery_id, kind, ref_id) DO UPDATE SET title = excluded.title, status = excluded.status, checked_at = excluded.checked_at`,
		delivery, kind, id, title, status, tx.NowMillis())
	return err
}

// Resolution is what a reviewer does about a delivery that stopped.
type Resolution struct {
	Action string `json:"action" enum:"retry,confirm,send_again" doc:"retry: look again and send it if it is safe; confirm: it arrived; send_again: it did not arrive, send it"`
	ItemID string `json:"inbox_item_id" required:"false" pattern:"^(inb_[0-9a-z]{26})?$" doc:"With confirm: the inbox item in SpaceMan"`
}

// Resolve continues a delivery that failed or whose result nobody knows.
func (s *Service) Resolve(ctx context.Context, sc spaces.Scope, ref string, in Resolution) (Task, error) {
	var item spaceman.InboxItem
	if in.Action == "confirm" {
		if in.ItemID == "" {
			return Task{}, apperr.New(apperr.CodeInvalid, "name the inbox item in SpaceMan")
		}
		v, err := s.open(ctx, s.st.Read(), sc, ref)
		if err != nil {
			return Task{}, err
		}
		item = spaceman.InboxItem{ID: in.ItemID, Title: v.Title, Status: "unknown"}
		// When the token can see the item, it must be the right one. A token
		// that replaced another cannot, and then the reviewer is believed.
		if c, err := s.spaces.SpaceMan(ctx, spaces.ForInbox); err == nil {
			if got, err := c.InboxItem(ctx, v.space.UpstreamID, in.ItemID); err == nil {
				if got.CorrelationID != correlation(v.ID, v.ApprovedRevision) {
					return Task{}, apperr.New(apperr.CodeInvalid, "this inbox item belongs to something else")
				}
				item = got
			}
		}
	}
	return s.change(ctx, sc, "delivery.resolve", ref, func(tx *sqlitedb.Tx, v view) error {
		if !v.acc.Review {
			return errReviewer
		}
		var id, state string
		var admin bool
		err := tx.QueryRowContext(ctx, `SELECT id, state, needs_admin FROM deliveries WHERE task_id = ? AND revision = ?`, v.ID, v.ApprovedRevision).Scan(&id, &state, &admin)
		if err != nil || state != stateFailed && !admin && (state != stateRetrying || in.Action != "retry") {
			return apperr.New(apperr.CodeConflict, "there is nothing to decide about this delivery")
		}
		said := ""
		switch in.Action {
		case "confirm":
			if state == stateFailed {
				return apperr.New(apperr.CodeConflict, "SpaceMan refused this; send it again")
			}
			return s.delivered(ctx, tx, id, item, sc.Actor.Name)
		case "retry":
			next := stateUncertain
			if state != stateUncertain {
				next = statePending
			}
			said = "asked to try the delivery again"
			_, err = tx.ExecContext(ctx, `UPDATE deliveries SET state = ?, needs_admin = 0, next_attempt_at = ?, updated_at = ? WHERE id = ?`, next, tx.NowMillis(), tx.NowMillis(), id)
		case "send_again":
			said = "checked that SpaceMan does not have this and sent it again"
			_, err = tx.ExecContext(ctx, `UPDATE deliveries SET state = 'pending', needs_admin = 0, first_attempt_at = NULL, credential = '', next_attempt_at = ?, updated_at = ? WHERE id = ?`,
				tx.NowMillis(), tx.NowMillis(), id)
		default:
			return apperr.New(apperr.CodeInvalid, "%q is not an action", in.Action)
		}
		if err != nil {
			return err
		}
		t, err := s.set(ctx, tx, v.ID, v.State)
		if err != nil {
			return err
		}
		tx.AfterCommit(s.Wake)
		return s.record(ctx, tx, "delivery_"+in.Action, t, sc.Actor.Name, said, nil)
	})
}

// upstream turns SpaceMan's words into the ones shown here. An inbox item that
// is done without a task says only that somebody handled it, so it is never
// shown as completed work.
func upstream(item spaceman.InboxItem, task *spaceman.Task) string {
	if task != nil {
		switch task.Status {
		case "backlog", "ready":
			return "planned"
		case "running", "blocked", "review":
			return "in_progress"
		case "done":
			return "completed"
		case "cancelled":
			return "cancelled"
		case "failed":
			return "failed"
		}
		return "unknown"
	}
	switch item.Status {
	case "new":
		return "received"
	case "in_progress", "deferred", "done":
		return "acknowledged"
	case "rejected":
		return "cancelled"
	}
	return "unknown"
}

// Follow asks SpaceMan what became of delivered tasks, those asked about
// longest ago first.
func (s *Service) Follow(ctx context.Context) error {
	c, err := s.spaces.SpaceMan(ctx, spaces.ForInbox)
	if errors.Is(err, spaces.ErrNotConnected) {
		return nil
	}
	if err != nil {
		return err
	}
	type open struct{ id, taskID, space, item, state, reason string }
	rows, err := s.st.Read().QueryContext(ctx, `SELECT d.id, d.task_id, d.upstream_space, d.inbox_item_id, d.upstream_state, d.upstream_reason FROM deliveries d JOIN tasks t ON t.id = d.task_id
		WHERE d.state = 'delivered' AND t.state = 'in_spaceman' AND d.delivered_at > ? ORDER BY coalesce(d.checked_at, 0) LIMIT ?`, time.Now().Add(-followFor).UnixMilli(), followBatch)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (o open, err error) {
		err = r.Scan(&o.id, &o.taskID, &o.space, &o.item, &o.state, &o.reason)
		return o, err
	})
	if err != nil {
		return err
	}
	for _, o := range list {
		item, err := c.InboxItem(ctx, o.space, o.item)
		var task *spaceman.Task
		if err == nil && item.LinkedKind == "task" && item.LinkedID != "" {
			var got spaceman.Task
			if got, err = c.Task(ctx, o.space, item.LinkedID); err == nil {
				task = &got
			}
		}
		state, why := "unknown", ""
		switch status := spaceman.Status(err); {
		case err == nil:
			state, why = upstream(item, task), item.StatusReason
		case status == http.StatusNotFound:
			// Deleted, or the token was replaced: nothing can be said.
		default:
			return spaces.Upstream(err) // SpaceMan is away; keep what was known
		}
		if err := s.followed(ctx, o.id, o.taskID, item, task, state, why, state != o.state || why != o.reason); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) followed(ctx context.Context, id, taskID string, item spaceman.InboxItem, task *spaceman.Task, state, why string, changed bool) error {
	return s.st.Tx(ctx, "delivery.follow", func(tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE deliveries SET upstream_state = ?, upstream_reason = ?, checked_at = ? WHERE id = ?`, state, why, tx.NowMillis(), id); err != nil {
			return err
		}
		if item.ID != "" {
			if err := reference(ctx, tx, id, "inbox_item", item.ID, item.Title, item.Status); err != nil {
				return err
			}
			if item.LinkedID != "" {
				title, status := "", ""
				if task != nil {
					title, status = task.Title, task.Status
				}
				if err := reference(ctx, tx, id, item.LinkedKind, item.LinkedID, title, status); err != nil {
					return err
				}
			}
		}
		if !changed {
			return nil
		}
		action, next := "progress", InSpaceMan
		if state == "completed" {
			action, next = "completed", Done
		}
		t, err := s.set(ctx, tx, taskID, next)
		if err != nil {
			return err
		}
		said := map[string]string{"planned": "planned this", "in_progress": "is working on this", "completed": "completed this",
			"cancelled": "declined or cancelled this", "failed": "failed at this", "acknowledged": "looked at this", "unknown": "does not say any more what it does with this"}[state]
		if why = strings.TrimSpace(why); why != "" && said != "" {
			said += ": " + why
		}
		return s.record(ctx, tx, action, t, "SpaceMan", said, map[string]any{"upstream_state": state})
	})
}
