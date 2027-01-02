package board

// Files that an agent hands over in SpaceMan for the requester of a task. They
// are taken in here and shown to reviewers only: nobody else learns that there
// is one, so nothing of them goes into the history, an event or a log.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// States of a handed-over file.
const (
	handWaiting = "waiting"
	handStored  = "stored"
	handRefused = "refused"
)

const (
	// A closed task may still get a file, or have one taken back. It is looked
	// at for lookFor after it was closed: every lookAgain while it has files,
	// every lookForMore while it has none. Later only those with files are, once
	// a day.
	lookFor     = 30 * 24 * time.Hour
	lookAgain   = 10 * time.Minute
	lookForMore = time.Hour
	lookLate    = 24 * time.Hour
	// giveUp ends the tries for a file. SpaceMan keeps one for at least so long.
	giveUp = 30 * 24 * time.Hour
	// notNow is how long to wait when trying again at once cannot help.
	notNow = time.Hour
	// maxListed bounds what one answer can add; SpaceMan hands over 20 at most.
	maxListed  = 40
	maxCaption = 500 // characters, as in SpaceMan
)

// Handed is a file that an agent handed over for the requester. Its name and
// caption are an agent's words: plain text, not to be trusted.
type Handed struct {
	Name         string    `json:"name"`
	Caption      string    `json:"caption"`
	Size         int64     `json:"size"`
	HandedOverAt time.Time `json:"handed_over_at"`
	State        string    `json:"state" enum:"waiting,stored,refused" doc:"waiting: not fetched yet; stored: here; refused: not taken"`
	Reason       string    `json:"reason" doc:"Why it is not here"`
	// File is the copy kept here, which GET /tasks/{id}/files/{file} serves.
	File *files.File `json:"file,omitempty"`
}

// handed returns the handed-over files of a task. Only a reviewer may see them.
func handed(ctx context.Context, q querier, taskID string) ([]Handed, error) {
	rows, err := q.QueryContext(ctx, `SELECT name, caption, size, handed_over_at, state, reason, coalesce(file_id, '') FROM task_handovers WHERE task_id = ? ORDER BY handed_over_at, attachment_id`, taskID)
	var ids []string
	out, err := store.Collect(rows, err, func(r *sql.Rows) (h Handed, err error) {
		var at int64
		var file string
		err = r.Scan(&h.Name, &h.Caption, &h.Size, &at, &h.State, &h.Reason, &file)
		h.HandedOverAt = sqlitedb.FromMillis(at)
		ids = append(ids, file)
		return h, err
	})
	if err != nil {
		return nil, err
	}
	for i, id := range ids {
		if id == "" {
			continue
		}
		f, err := files.Get(ctx, q, id)
		if err != nil {
			return nil, err
		}
		out[i].File = &f
	}
	return out, nil
}

//nolint:gochecknoglobals // read-only
var (
	// An ID becomes part of an address, so it is nothing but these.
	attachmentID = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	sha256Hex    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// plain is one line of what an agent wrote, without credentials and without
// what would turn the text around it.
func plain(text string) string {
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Bidi_Control, r):
			return -1
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, secret.RemoveString(text)))
	if r := []rune(text); len(r) > maxCaption {
		text = string(r[:maxCaption])
	}
	return text
}

// listed makes the files of a task those that SpaceMan lists now. One that it
// does not list any more was taken back: it goes, with its content.
func (s *Service) listed(ctx context.Context, taskID string, list []spaceman.RequesterFile) error {
	now := map[string]spaceman.RequesterFile{}
	for _, f := range list[:min(len(list), maxListed)] {
		if attachmentID.MatchString(f.AttachmentID) {
			now[f.AttachmentID] = f
		}
	}
	had := func(ctx context.Context, q querier) ([]string, error) {
		rows, err := q.QueryContext(ctx, `SELECT attachment_id FROM task_handovers WHERE task_id = ?`, taskID)
		return store.Collect(rows, err, func(r *sql.Rows) (id string, err error) { err = r.Scan(&id); return id, err })
	}
	same := func(ids []string) bool {
		return len(ids) == len(now) && !slices.ContainsFunc(ids, func(id string) bool { _, ok := now[id]; return !ok })
	}
	// Asked about every minute: nothing is written when nothing changed.
	if ids, err := had(ctx, s.st.Read()); err != nil || same(ids) {
		return err
	}
	return s.st.Tx(ctx, "handover.listed", func(tx *sqlitedb.Tx) error {
		ids, err := had(ctx, tx)
		if err != nil || same(ids) {
			return err
		}
		for _, id := range ids {
			if _, ok := now[id]; ok {
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM task_handovers WHERE task_id = ? AND attachment_id = ?`, taskID, id); err != nil {
				return err
			}
		}
		for id, f := range now {
			if slices.Contains(ids, id) {
				continue
			}
			state, why, size := handWaiting, "", f.Size
			if size < 0 || !sha256Hex.MatchString(f.SHA256) {
				state, why, size = handRefused, "SpaceMan does not say its size and hash.", 0
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO task_handovers (task_id, attachment_id, name, size, sha256, caption, handed_over_at, state, reason, seen_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, taskID, id, files.CleanName(secret.RemoveString(f.Name)), size, f.SHA256, plain(f.Caption), f.HandedOverAt.UnixMilli(), state, why, tx.NowMillis()); err != nil {
				return err
			}
		}
		if err := files.Sweep(ctx, tx); err != nil {
			return err
		}
		tx.AfterCommit(s.wakeFetch)
		return s.st.Notify(ctx, tx, store.Change{Kind: "task", Action: "update", ID: taskID})
	})
}

// followClosed looks for files of tasks that SpaceMan has finished with: control
// there may still hand one over, or take one back.
func (s *Service) followClosed(ctx context.Context, c *spaceman.Client) error {
	type closed struct{ id, taskID, space, item string }
	now := time.Now()
	rows, err := s.st.Read().QueryContext(ctx, `SELECT d.id, d.task_id, d.upstream_space, d.inbox_item_id FROM deliveries d JOIN tasks t ON t.id = d.task_id AND t.approved_revision = d.revision
		WHERE d.state = 'delivered' AND t.state IN ('done', 'archived') AND d.delivered_at > ?1 AND CASE
			WHEN EXISTS (SELECT 1 FROM task_handovers h WHERE h.task_id = t.id) THEN coalesce(d.checked_at, 0) <= CASE WHEN t.closed_at > ?2 THEN ?3 ELSE ?4 END
			ELSE t.closed_at > ?2 AND coalesce(d.checked_at, 0) <= ?5 END
		ORDER BY coalesce(d.checked_at, 0) LIMIT ?6`, now.Add(-followFor).UnixMilli(), now.Add(-lookFor).UnixMilli(), now.Add(-lookAgain).UnixMilli(),
		now.Add(-lookLate).UnixMilli(), now.Add(-lookForMore).UnixMilli(), followBatch)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (o closed, err error) {
		err = r.Scan(&o.id, &o.taskID, &o.space, &o.item)
		return o, err
	})
	if err != nil {
		return err
	}
	for _, o := range list {
		item, err := c.InboxItem(ctx, o.space, o.item)
		switch {
		case err == nil:
			if err := s.listed(ctx, o.taskID, item.RequesterFiles); err != nil {
				return err
			}
		case spaceman.Status(err) != http.StatusNotFound:
			return spaces.Upstream(err)
			// Not found: deleted, or filed with another token. What is here stays.
		}
		if err := s.st.Tx(ctx, "handover.looked", func(tx *sqlitedb.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE deliveries SET checked_at = ? WHERE id = ?`, tx.NowMillis(), o.id)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) wakeFetch() {
	select {
	case s.fetch <- struct{}{}:
	default:
	}
}

// Fetch takes in handed-over files, one at a time, until ctx ends.
func (s *Service) Fetch(ctx context.Context) {
	ctx = store.System(ctx, "handover")
	for ctx.Err() == nil {
		worked, err := s.FetchNext(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("fetch a handed-over file", "error", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-s.fetch:
		case <-time.After(idle):
		}
	}
}

type waiting struct {
	task, attachment, name, sha256, space, upstream string
	size                                            int64
	attempts                                        int
	seen                                            time.Time
}

// errTakenBack: the file stopped being wanted while it was fetched.
var errTakenBack = errors.New("taken back") //nolint:gochecknoglobals // sentinel

// FetchNext takes in the handed-over file that is due longest, and reports
// whether there was one. A file that is here is not fetched again.
func (s *Service) FetchNext(ctx context.Context) (bool, error) {
	var w waiting
	var seen int64
	err := s.st.Read().QueryRowContext(ctx, `SELECT h.task_id, h.attachment_id, h.name, h.sha256, h.size, h.attempts, h.seen_at, t.space_id, d.upstream_space
		FROM task_handovers h JOIN tasks t ON t.id = h.task_id JOIN deliveries d ON d.task_id = t.id AND d.revision = t.approved_revision
		WHERE h.state = 'waiting' AND h.next_attempt_at <= ? ORDER BY h.next_attempt_at, h.seen_at, h.attachment_id LIMIT 1`, time.Now().UnixMilli()).
		Scan(&w.task, &w.attachment, &w.name, &w.sha256, &w.size, &w.attempts, &seen, &w.space, &w.upstream)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	w.seen = sqlitedb.FromMillis(seen)
	err = s.take(ctx, w)
	if err == nil || errors.Is(err, errTakenBack) {
		return true, nil
	}
	// Stopping is no failure of the file.
	if stopped := ctx.Err(); stopped != nil {
		return true, stopped
	}
	state, why, wait, unknown := failure(err, w)
	if state == handWaiting && time.Since(w.seen) > giveUp {
		state = handRefused
	}
	if serr := s.st.Tx(ctx, "handover.failed", func(tx *sqlitedb.Tx) error {
		changed, err := store.Changed(ctx, tx, `UPDATE task_handovers SET state = ?, reason = ? WHERE task_id = ? AND attachment_id = ? AND (state <> ? OR reason <> ?)`,
			state, why, w.task, w.attachment, state, why)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE task_handovers SET attempts = attempts + 1, next_attempt_at = ? WHERE task_id = ? AND attachment_id = ?`,
			tx.Now().Add(wait).UnixMilli(), w.task, w.attachment); err != nil || !changed {
			return err
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "task", Action: "update", ID: w.task})
	}); serr != nil {
		return true, serr
	}
	return true, unknown
}

// failure says what a failed try means. unknown is an error for the log; those
// of SpaceMan are not, because they name the file in their address.
func failure(err error, w waiting) (state, why string, wait time.Duration, unknown error) {
	var limit *files.Refused
	var network net.Error
	var answer *spaceman.Error
	switch {
	case errors.As(err, &limit):
		switch limit.Reason {
		case files.ReasonTooLarge:
			return handWaiting, "It is larger than the limit for one file under Settings, Files.", notNow, nil
		case files.ReasonPerson:
			return handWaiting, "This space has handed over as much as may be added in 24 hours. SpaceMate tries again.", notNow, nil
		}
		return handWaiting, "There is no room for more files. An administrator can make some under Settings, Storage.", notNow, nil
	case errors.Is(err, errTooMany):
		return handWaiting, "This task has as many files as the limit under Settings, Files allows.", notNow, nil
	case errors.Is(err, files.ErrNotAsSaid):
		return handRefused, "What SpaceMan sent is not the file it announced.", 0, nil
	case errors.Is(err, spaces.ErrNotConnected):
		return handWaiting, "SpaceMan is not set up under Settings.", time.Minute, nil
	case errors.As(err, &answer):
		wait = min(notNow, max(backoff(w.attempts), answer.RetryAfter))
		switch answer.Status {
		case http.StatusNotFound, http.StatusForbidden:
			// To a token that may not, SpaceMan says that there is nothing.
			return handWaiting, "SpaceMan did not give this file: the inbox token needs the permission attachment:read_own, or the file is gone there. SpaceMate tries again.", notNow, nil
		case http.StatusUnauthorized:
			return handWaiting, "SpaceMan refused the inbox token.", wait, nil
		}
		return handWaiting, fmt.Sprintf("SpaceMan answered %d. SpaceMate tries again.", answer.Status), wait, nil
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network), errors.Is(err, io.ErrUnexpectedEOF):
		return handWaiting, "The file did not arrive from SpaceMan. SpaceMate tries again.", min(notNow, backoff(w.attempts)), nil
	}
	return handWaiting, "It could not be taken in. SpaceMate tries again.", notNow, err
}

// backoff is how long to wait after so many tries.
func backoff(attempts int) time.Duration { return wait(attempts) }

//nolint:gochecknoglobals // sentinel
var errTooMany = errors.New("too many files for a task")

// take fetches a file and stores it.
func (s *Service) take(ctx context.Context, w waiting) error {
	cfg, err := settings.Files.Get(ctx, s.st.Read())
	if err != nil {
		return err
	}
	var has int
	if err := s.st.Read().QueryRowContext(ctx, `SELECT count(*) FROM task_handovers WHERE task_id = ? AND state = 'stored'`, w.task).Scan(&has); err != nil {
		return err
	}
	if has >= cfg.TaskFiles {
		return errTooMany
	}
	stored := func(tx *sqlitedb.Tx, file string) error {
		ok, err := store.Changed(ctx, tx, `UPDATE task_handovers SET state = 'stored', reason = '', file_id = ? WHERE task_id = ? AND attachment_id = ? AND state = 'waiting'`, file, w.task, w.attachment)
		if err != nil {
			return err
		}
		if !ok {
			return errTakenBack
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "task", Action: "update", ID: w.task})
	}
	// Another task that is linked to the same one may have it already.
	var have string
	err = s.st.Tx(ctx, "handover.reuse", func(tx *sqlitedb.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT f.id FROM task_handovers h JOIN files f ON f.id = h.file_id WHERE h.attachment_id = ? AND h.sha256 = ? AND f.state = 'stored' LIMIT 1`,
			w.attachment, w.sha256).Scan(&have)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return stored(tx, have)
	})
	if err != nil || have != "" {
		return err
	}
	c, err := s.spaces.SpaceMan(ctx, spaces.ForInbox)
	if err != nil {
		return err
	}
	// Room for other transfers is waited for within this time too.
	ctx, cancel := context.WithTimeout(ctx, files.TransferTime(w.size))
	defer cancel()
	// The space pays, as a person does for what they upload.
	return s.files.Import(ctx, files.Import{Source: "spaceman", By: "spaceman:" + w.space, Name: w.name, Size: w.size, SHA256: w.sha256},
		func(ctx context.Context, out io.Writer) error { return c.Download(ctx, w.upstream, w.attachment, out) }, stored)
}
