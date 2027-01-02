package board

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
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
	// uploadLifetime is how long an upload that no item uses is certain to be
	// there; SpaceMan removes it after 24 hours.
	uploadLifetime = 20 * time.Hour
	// justUploaded is how old an upload may be to be certainly there.
	justUploaded = 10 * time.Minute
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
	id, taskID, space, correlation, credential, state string
	item                                              spaceman.NewInboxItem
	attempts                                          int
	first                                             time.Time // when the item was first sent; now, if it never was
	tried                                             bool      // the item was sent before
	renewed                                           bool      // the files were uploaded again after a refusal
	files                                             []upload
}

// upload is a file of a delivery. attachment is its ID in SpaceMan, once it is
// there.
type upload struct {
	id, name, mediaType, key, attachment string
	size                                 int64
	at                                   time.Time
}

// newUploadKey is the SQL of a key that no upload had before. The same key gives
// the same attachment, so it changes only when that one cannot be used any more.
const newUploadKey = `'spacemate:file:' || lower(hex(randomblob(16)))`

// uncertain says that an earlier attempt may have arrived.
func (d delivery) uncertain() bool { return d.state == stateUncertain }

// uploaded reports whether SpaceMan has a file that test holds for.
func (d delivery) uploaded(test func(upload) bool) bool {
	return slices.ContainsFunc(d.files, func(f upload) bool { return f.attachment != "" && test(f) })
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
	// file has just been uploaded; renew: all have to be uploaded again.
	file  *upload
	renew bool
	// refused: the renewal follows a refusal of the item.
	refused bool
	// audit is said of err in the audit log, which has no names of files.
	audit string
}

// due returns the delivery that is due longest, or nil.
func (s *Service) due(ctx context.Context) (*delivery, error) {
	var d delivery
	var first sql.NullInt64
	q := s.st.Read()
	err := q.QueryRowContext(ctx, `SELECT id, task_id, state, upstream_space, correlation_id, credential, title, body, urgency, attempts, first_attempt_at, renewed FROM deliveries
		WHERE state IN ('pending', 'retrying', 'uncertain') AND needs_admin = 0 AND next_attempt_at <= ? ORDER BY next_attempt_at, id LIMIT 1`, time.Now().UnixMilli()).
		Scan(&d.id, &d.taskID, &d.state, &d.space, &d.correlation, &d.credential, &d.item.Title, &d.item.Body, &d.item.Urgency, &d.attempts, &first, &d.renewed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // nothing is due
	}
	if err != nil {
		return nil, err
	}
	d.first, d.tried = time.Now(), first.Valid
	if first.Valid {
		d.first = sqlitedb.FromMillis(first.Int64)
	}
	d.item.ContentType, d.item.CorrelationID = "text/markdown", d.correlation
	rows, err := q.QueryContext(ctx, `SELECT f.id, f.name, f.media_type, f.size, r.upload_key, r.attachment_id, coalesce(r.uploaded_at, 0) FROM delivery_files r JOIN files f ON f.id = r.file_id
		WHERE r.delivery_id = ? ORDER BY r.position`, d.id)
	d.files, err = store.Collect(rows, err, func(r *sql.Rows) (f upload, err error) {
		var at int64
		err = r.Scan(&f.id, &f.name, &f.mediaType, &f.size, &f.key, &f.attachment, &at)
		f.at = sqlitedb.FromMillis(at)
		return f, err
	})
	return &d, err
}

// DeliverNext takes one step of the delivery that is due longest, an upload or
// the item itself, and reports whether there was one. What it did is stored
// before the next step, so it can stop anywhere.
func (s *Service) DeliverNext(ctx context.Context) (bool, error) {
	d, err := s.due(ctx)
	if err != nil || d == nil {
		return false, err
	}
	out, err := s.attempt(ctx, *d)
	var network net.Error
	if errors.As(out.err, &network) {
		s.spaces.LogFailed(ctx, "the delivery of a task", out.err)
	}
	if err != nil || out.state == "" {
		return true, err
	}
	// The result is kept even when the server is stopping.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return true, s.settle(ctx, *d, out)
}

// begin says that the item is about to be sent: from here on it may have
// arrived. It returns false when somebody decided about the delivery meanwhile.
func (s *Service) begin(ctx context.Context, d delivery) (ok bool, err error) {
	err = s.st.Tx(ctx, "delivery.begin", func(tx *sqlitedb.Tx) error {
		ok, err = store.Changed(ctx, tx, `UPDATE deliveries SET state = 'delivering', first_attempt_at = coalesce(first_attempt_at, ?), updated_at = ? WHERE id = ? AND state = ? AND needs_admin = 0`,
			tx.NowMillis(), tx.NowMillis(), d.id, d.state)
		return err
	})
	return ok, err
}

// again is the outcome of an attempt that changed nothing. It keeps what is
// known: whether an earlier one may have arrived.
func (d delivery) again(err error, counted bool) outcome {
	o := outcome{state: stateRetrying, err: err, wait: wait(d.attempts), counted: counted}
	if d.uncertain() {
		o.state = stateUncertain
	}
	var e *spaceman.Error
	if errors.As(err, &e) {
		o.wait = max(o.wait, min(e.RetryAfter, time.Hour))
	}
	return o
}

func (s *Service) attempt(ctx context.Context, d delivery) (outcome, error) {
	c, err := s.spaces.SpaceMan(ctx, spaces.ForInbox)
	if err != nil {
		return d.again(err, false), nil
	}
	cred := c.Fingerprint()
	// Uploads that may be gone, or that another token made.
	renew := d.uploaded(func(f upload) bool { return time.Since(f.at) > uploadLifetime }) ||
		!d.uncertain() && d.credential != "" && d.credential != cred && d.uploaded(func(upload) bool { return true })
	// With files, what is sent again may differ, and then the key does not help:
	// so the item is looked for first, also when it certainly was refused.
	if d.uncertain() || d.tried && len(d.files) > 0 {
		item, err := c.FindInboxItem(ctx, d.space, d.correlation, d.first.Add(-clockSkew))
		switch {
		case errors.Is(err, spaceman.ErrTooMany):
			return outcome{state: stateUncertain, err: err, admin: true, cred: d.credential}, nil
		case err != nil:
			return d.again(err, false), nil
		case item != nil:
			return outcome{state: stateDelivered, item: *item, cred: cred}, nil
		case !d.uncertain(): // it certainly was refused
		case d.credential != "" && d.credential != cred:
			return outcome{state: stateUncertain, admin: true, cred: d.credential,
				err: errors.New("the inbox token was replaced, and the new one cannot see what the old one sent")}, nil
		case time.Since(d.first) > keyLifetime:
			return outcome{state: stateUncertain, admin: true, cred: d.credential,
				err: errors.New("SpaceMan shows no such item, but it is too late to send it again without risking a second one")}, nil
		}
	}
	if renew {
		return outcome{state: statePending, renew: true, cred: cred}, nil
	}
	for _, f := range d.files {
		if f.attachment == "" {
			return s.upload(ctx, c, d, f), nil
		}
		d.item.AttachmentIDs = append(d.item.AttachmentIDs, f.attachment)
	}
	if ok, err := s.begin(ctx, d); err != nil || !ok {
		return outcome{}, err
	}
	item, err := c.CreateInboxItem(ctx, d.space, d.correlation, d.item)
	status := spaceman.Status(err)
	switch {
	case err == nil:
		return outcome{state: stateDelivered, item: item, counted: true, cred: cred}, nil
	case spaceman.NotSent(err), status == http.StatusTooManyRequests,
		// Refused before anything happened; an administrator can repair it.
		status == http.StatusUnauthorized, status == http.StatusForbidden:
		return d.again(err, true), nil
	case status == http.StatusUnprocessableEntity && !d.renewed && d.uploaded(func(f upload) bool { return time.Since(f.at) > justUploaded }):
		// A file may be gone there. The refused key can be used again.
		return outcome{state: statePending, renew: true, refused: true, counted: true, cred: cred}, nil
	case status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusConflict:
		return outcome{state: stateFailed, err: err, counted: true, cred: cred}, nil
	default:
		return outcome{state: stateUncertain, err: err, wait: max(settle, wait(d.attempts)), counted: true, cred: cred}, nil
	}
}

// upload gives SpaceMan one file. Doing it twice is harmless: the same key gives
// the same attachment, and one that no item uses is removed there.
func (s *Service) upload(ctx context.Context, c *spaceman.Client, d delivery, f upload) outcome {
	refused := func(err error) outcome {
		return outcome{state: stateFailed, err: err, counted: true, cred: c.Fingerprint(), audit: fmt.Sprintf("the file %s was not taken (status %d)", f.id, spaceman.Status(err))}
	}
	cfg, err := settings.SpaceMan.Get(ctx, s.st.Read())
	if err != nil {
		return d.again(err, false)
	}
	// Asked first: in the middle of a file that is too large, SpaceMan may only
	// close the connection.
	if f.size > int64(cfg.MaxFileMB)<<20 {
		return refused(fmt.Errorf("the file “%s” (%s) is larger than SpaceMan takes, %d MB. When SpaceMan allows more, change it under Settings, SpaceMan", f.name, size(f.size), cfg.MaxFileMB))
	}
	content, _, err := s.files.Open(ctx, f.id, false)
	if err != nil {
		return d.again(err, false)
	}
	defer func() { _ = content.Close() }()
	id, err := c.Upload(ctx, d.space, f.key, spaceman.NewAttachment{Name: f.name, MediaType: f.mediaType, Size: f.size, Content: content})
	if err == nil {
		f.attachment = id
		return outcome{state: statePending, file: &f, cred: c.Fingerprint()}
	}
	// What each answer of SpaceMan to an upload means is decided here only.
	var answer *spaceman.Error
	errors.As(err, &answer)
	switch status := spaceman.Status(err); {
	case status == http.StatusForbidden, status == http.StatusNotFound && answer.Code == "not_found":
		// To a token that may not know, SpaceMan says that there is nothing.
		o := d.again(err, true)
		o.err = errors.New("SpaceMan does not take files for this space: the inbox token needs the permission attachment:write, or the space is not there any more. SpaceMate goes on by itself once that is repaired")
		return o
	case status == 0, status == http.StatusUnauthorized, status == http.StatusRequestTimeout, status == http.StatusTooManyRequests,
		status >= 500 && status != http.StatusInsufficientStorage:
		return d.again(err, true)
	case status == http.StatusNotFound, status == http.StatusMethodNotAllowed:
		return refused(errors.New("this SpaceMan does not take files; it may be too old"))
	}
	return refused(fmt.Errorf("SpaceMan did not take the file “%s” (%s): %w", f.name, size(f.size), err))
}

// renewUploads makes all files of a delivery be uploaded again.
func renewUploads(ctx context.Context, tx *sqlitedb.Tx, delivery string) error {
	_, err := tx.ExecContext(ctx, `UPDATE delivery_files SET attachment_id = '', uploaded_at = NULL, upload_key = `+newUploadKey+` WHERE delivery_id = ?`, delivery)
	return err
}

// tryAgain prepares the files of a refused delivery. When an upload was
// refused, those before it are still there and count against the quota: only
// the others get new keys, and old ones are renewed by the attempt. When the
// item was refused, one of them may be gone, so all are uploaded again.
func tryAgain(ctx context.Context, tx *sqlitedb.Tx, delivery string) error {
	res, err := tx.ExecContext(ctx, `UPDATE delivery_files SET upload_key = `+newUploadKey+` WHERE delivery_id = ? AND attachment_id = ''`, delivery)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return renewUploads(ctx, tx, delivery)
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
	}
	// An error of the connection names addresses: it is for the log only.
	var network net.Error
	if errors.As(err, &network) {
		if why := spaceman.Why(err); why != "" {
			return "SpaceMan could not be reached: " + why + "."
		}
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
		// A reviewer may have decided while a file was on its way. The decision
		// stands: what was found out before it is dropped. While the item is
		// sent, nothing can be decided.
		res, err := tx.ExecContext(ctx, `UPDATE deliveries SET state = ?, attempts = ?, credential = ?, next_attempt_at = ?, needs_admin = ?, last_error = ?, renewed = max(renewed, ?), updated_at = ?
			WHERE id = ? AND state IN (?, 'delivering')`,
			o.state, attempts, cred, tx.Now().Add(o.wait).UnixMilli(), o.admin, reason(o.err), o.refused, tx.NowMillis(), d.id, d.state)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			o = outcome{file: o.file}
		}
		if o.renew {
			if err := renewUploads(ctx, tx, d.id); err != nil {
				return err
			}
		}
		if o.file != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE delivery_files SET attachment_id = ?, uploaded_at = ? WHERE delivery_id = ? AND upload_key = ?`, o.file.attachment, tx.NowMillis(), d.id, o.file.key); err != nil {
				return err
			}
		}
		switch {
		case o.state == "": // overruled
			return nil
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
			return s.record(ctx, tx, "delivery_failed", t, "SpaceMate", said, map[string]any{"error": cmp.Or(o.audit, reason(o.err))})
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
	Action string `json:"action" enum:"retry,confirm,send_again,without_files" doc:"retry: look again and send it if it is safe; confirm: it arrived; send_again: it did not arrive, send it; without_files: SpaceMan does not take the files, send it without them"`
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
		if err != nil || state != stateFailed && !admin && (state != stateRetrying || in.Action != "retry" && in.Action != "without_files") {
			return apperr.New(apperr.CodeConflict, "there is nothing to decide about this delivery")
		}
		said, details := "", map[string]any(nil)
		if state == stateFailed && (in.Action == "retry" || in.Action == "send_again") {
			if err := tryAgain(ctx, tx, id); err != nil {
				return err
			}
		}
		if in.Action != "confirm" {
			// A person looked: one more renewal by itself is fine.
			if _, err := tx.ExecContext(ctx, `UPDATE deliveries SET renewed = 0 WHERE id = ?`, id); err != nil {
				return err
			}
		}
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
		case "without_files":
			attached, ferr := files.OfTask(ctx, tx, v.ID)
			if ferr != nil {
				return ferr
			}
			res, ferr := tx.ExecContext(ctx, `DELETE FROM delivery_files WHERE delivery_id = ?`, id)
			if ferr != nil {
				return ferr
			}
			if n, ferr := res.RowsAffected(); ferr != nil || n == 0 || state == stateUncertain {
				return errors.Join(ferr, apperr.New(apperr.CodeConflict, "only a task whose files SpaceMan does not take can be sent without them"))
			}
			ids := []string{}
			for _, f := range attached {
				ids = append(ids, f.ID)
			}
			said, details = "decided to send this to SpaceMan without its files", map[string]any{"files_left_out": ids}
			_, err = tx.ExecContext(ctx, `UPDATE deliveries SET state = 'pending', body = ?, next_attempt_at = ?, updated_at = ? WHERE id = ?`,
				s.payload(v.Task, v.space, attached, true).Body, tx.NowMillis(), tx.NowMillis(), id)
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
		return s.record(ctx, tx, "delivery_"+in.Action, t, sc.Actor.Name, said, details)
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
	l := newLook(ctx, c)
	for _, o := range list {
		item, err := c.InboxItem(ctx, o.space, o.item)
		if err == nil {
			if err := s.listed(ctx, l, o.taskID, o.item, item); err != nil {
				return err
			}
		}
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
	return s.followClosed(ctx, l)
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
		if task != nil {
			news, err := keepResult(ctx, tx, taskID, task.Result)
			if err != nil {
				return err
			}
			if news && !changed {
				return s.st.Notify(ctx, tx, store.Change{Kind: "task", Action: "update", ID: taskID})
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
