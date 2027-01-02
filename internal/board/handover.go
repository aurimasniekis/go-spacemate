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
	"strings"
	"sync"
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
	// SpaceMan forgets what was taken back after about a day, so more often.
	lookLate = 12 * time.Hour
	// keptThere is how long SpaceMan keeps a file for certain after it was
	// handed over.
	keptThere = 30 * 24 * time.Hour
	// giveUp ends the tries for a file.
	giveUp = keptThere
	// keptHidden is how long the content of a file that was taken back stays, in
	// case the answer that left it out was wrong.
	keptHidden = 7 * 24 * time.Hour
	// newRound is how long a file that was given up rests before it may be tried
	// again.
	newRound = 24 * time.Hour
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
	rows, err := q.QueryContext(ctx, `SELECT name, caption, size, handed_over_at, state, reason, coalesce(file_id, '') FROM task_handovers WHERE task_id = ? AND gone_at IS NULL ORDER BY handed_over_at, attachment_id`, taskID)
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

// A look is one pass of asking SpaceMan about items.
type look struct {
	c *spaceman.Client
	// handsOver reports whether this SpaceMan lists files at all. It asks once,
	// and only when a list is empty.
	handsOver func() bool
	// warned: an unreadable list was logged in this pass.
	warned bool
}

func newLook(ctx context.Context, c *spaceman.Client) *look {
	return &look{c: c, handsOver: sync.OnceValue(func() bool {
		v, err := c.Version(ctx)
		return err == nil && spaces.HandsOver(v)
	})}
}

// A change of the row of one handed-over file.
type handChange struct {
	id string
	// is is what SpaceMan lists; nil when it does not list the file any more.
	is *spaceman.RequesterFile
	// had is the row; nil for a new file.
	had *handRow
	// takenBack: SpaceMan says that it was taken back, not only leaves it out.
	takenBack bool
}

type handRow struct {
	at, size                     int64
	task, caption, sha256, state string
	gone, here, missed, released bool
	// again: it was given up after giveUp, and may have a new round of tries.
	again bool
}

// changes compares the rows of a task with what SpaceMan lists for the task
// linked there. complete says that the list is all there is, so that a file that
// is missing was taken back.
// takenBack names the attachments that SpaceMan says were taken back, each with
// its task.
func changes(ctx context.Context, q querier, taskID, linked string, now map[string]spaceman.RequesterFile, takenBack map[spaceman.TakenBackFile]bool, complete bool) ([]handChange, error) {
	rows, err := q.QueryContext(ctx, `SELECT h.attachment_id, h.handed_over_at, h.size, h.caption, h.sha256, h.state, h.gone_at IS NOT NULL, coalesce(f.state = 'stored', 0), h.upstream_task, h.missed,
		EXISTS (SELECT 1 FROM task_release_files x WHERE x.file_id = h.file_id),
		h.state = 'refused' AND h.attempts > 0 AND h.wrong <= ? AND h.seen_at <= ? AND h.next_attempt_at <= ?
		FROM task_handovers h LEFT JOIN files f ON f.id = h.file_id WHERE h.task_id = ?`,
		len(wrongWaits), time.Now().Add(-giveUp).UnixMilli(), time.Now().UnixMilli(), taskID)
	had := map[string]handRow{}
	ids, err := store.Collect(rows, err, func(r *sql.Rows) (id string, err error) {
		var h handRow
		err = r.Scan(&id, &h.at, &h.size, &h.caption, &h.sha256, &h.state, &h.gone, &h.here, &h.task, &h.missed, &h.released, &h.again)
		had[id] = h
		return id, err
	})
	if err != nil {
		return nil, err
	}
	var out []handChange
	for _, id := range ids {
		h := had[id]
		f, ok := now[id]
		said := !ok && h.task == linked && takenBack[spaceman.TakenBackFile{AttachmentID: id, TaskID: h.task}]
		switch {
		// A released file belongs to its task: it is only hidden from the list.
		case said && (!h.gone || !h.released):
			out = append(out, handChange{id: id, had: &h, takenBack: true})
		case said:
		case ok && (f.HandedOverAt.UnixMilli() > h.at || plain(f.Caption) != h.caption || f.TaskID != h.task || h.gone || h.missed || h.again):
			out = append(out, handChange{id: id, is: &f, had: &h})
		// After keptThere SpaceMan may have cleaned up: that it does not list a
		// file then says nothing, and ours stays under our own retention.
		case !ok && complete && !h.gone && h.task == linked && time.Since(sqlitedb.FromMillis(h.at)) <= keptThere:
			out = append(out, handChange{id: id, had: &h})
		}
	}
	for id, f := range now {
		if _, ok := had[id]; !ok {
			out = append(out, handChange{id: id, is: &f})
		}
	}
	return out, nil
}

// listed brings the files of a task up to what SpaceMan's answer lists. One
// that it does not list any more was taken back: it is hidden, and goes after
// keptHidden unless it is listed again.
func (s *Service) listed(ctx context.Context, l *look, taskID, itemID string, item spaceman.InboxItem) error {
	// Only the item asked for, with its task, says anything about files.
	if item.ID != itemID || item.LinkedKind != "task" || item.LinkedID == "" {
		return nil
	}
	list := item.RequesterFiles
	complete := !list.Unreadable && len(list.Files) <= maxListed
	now := map[string]spaceman.RequesterFile{}
	unreadable := list.Unreadable
	for _, f := range list.Files[:min(len(list.Files), maxListed)] {
		if attachmentID.MatchString(f.AttachmentID) {
			if f.TaskID == "" {
				f.TaskID = item.LinkedID
			}
			now[f.AttachmentID] = f
		} else {
			complete, unreadable = false, true
		}
	}
	// What was taken back deletes, so only an answer whose list of files reads too
	// is believed.
	takenBack := map[spaceman.TakenBackFile]bool{}
	if list.Sent && !unreadable {
		for _, f := range item.TakenBack.Entries {
			takenBack[f] = true
		}
	}
	// Nothing of the list is said: not even which task has one.
	if unreadable && !l.warned {
		l.warned = true
		s.log.Warn("SpaceMan's list of files for requesters cannot be read; the files stay as they are")
	}
	// An older SpaceMan leaves the list out too. One that says what was taken
	// back always sends it.
	if complete && len(now) == 0 && !item.TakenBack.Sent {
		has := false
		if err := s.st.Read().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM task_handovers WHERE task_id = ? AND gone_at IS NULL)`, taskID).Scan(&has); err != nil {
			return err
		}
		complete = has && l.handsOver()
	}
	// Asked about every minute: nothing is written when nothing changed.
	if found, err := changes(ctx, s.st.Read(), taskID, item.LinkedID, now, takenBack, complete); err != nil || len(found) == 0 {
		return err
	}
	return s.st.Tx(ctx, "handover.listed", func(tx *sqlitedb.Tx) error {
		found, err := changes(ctx, tx, taskID, item.LinkedID, now, takenBack, complete)
		if err != nil || len(found) == 0 {
			return err
		}
		for _, c := range found {
			if err := apply(ctx, tx, taskID, c); err != nil {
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

func apply(ctx context.Context, tx *sqlitedb.Tx, taskID string, c handChange) error {
	f := c.is
	if c.takenBack && !c.had.released {
		_, err := tx.ExecContext(ctx, `DELETE FROM task_handovers WHERE task_id = ? AND attachment_id = ?`, taskID, c.id)
		return err
	}
	if f == nil {
		_, err := tx.ExecContext(ctx, `UPDATE task_handovers SET gone_at = ? WHERE task_id = ? AND attachment_id = ?`, tx.NowMillis(), taskID, c.id)
		return err
	}
	// Handed over anew, it starts afresh, but a copy of the same content that is
	// still here is not fetched again.
	anew := c.had != nil && f.HandedOverAt.UnixMilli() > c.had.at
	if c.had != nil && (!anew || c.had.state == handStored && c.had.here && c.had.sha256 == f.SHA256 && c.had.size == f.Size) {
		_, err := tx.ExecContext(ctx, `UPDATE task_handovers SET upstream_task = ?, caption = ?, handed_over_at = max(handed_over_at, ?), gone_at = NULL, missed = 0,
			next_attempt_at = CASE WHEN gone_at IS NULL THEN next_attempt_at ELSE 0 END WHERE task_id = ? AND attachment_id = ?`, f.TaskID, plain(f.Caption), f.HandedOverAt.UnixMilli(), taskID, c.id)
		if err == nil && c.had.again {
			_, err = tx.ExecContext(ctx, `UPDATE task_handovers SET state = 'waiting', reason = '', next_attempt_at = 0 WHERE task_id = ? AND attachment_id = ?`, taskID, c.id)
		}
		return err
	}
	state, why, size := handWaiting, "", f.Size
	if size < 0 || !sha256Hex.MatchString(f.SHA256) {
		state, why, size = handRefused, "SpaceMan does not say its size and hash.", 0
	}
	if anew {
		if _, err := tx.ExecContext(ctx, `DELETE FROM task_handovers WHERE task_id = ? AND attachment_id = ?`, taskID, c.id); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO task_handovers (task_id, attachment_id, upstream_task, name, size, sha256, caption, handed_over_at, state, reason, seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, taskID, c.id, f.TaskID, files.CleanName(secret.RemoveString(f.Name)), size, f.SHA256, plain(f.Caption), f.HandedOverAt.UnixMilli(), state, why, tx.NowMillis())
	return err
}

// givenUp is what a file waits for that SpaceMan did not give and does not list
// any more: no try is left that could give it up.
const givenUp = `state = 'waiting' AND missed = 1 AND gone_at IS NULL AND seen_at <= ?`

// forget removes the files that were taken back keptHidden ago, and gives up
// those that have waited for giveUp.
func (s *Service) forget(ctx context.Context) error {
	before, old := time.Now().Add(-keptHidden).UnixMilli(), time.Now().Add(-giveUp).UnixMilli()
	due := false
	if err := s.st.Read().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM task_handovers WHERE gone_at <= ? OR `+givenUp+`)`, before, old).Scan(&due); err != nil || !due {
		return err
	}
	return s.st.Tx(ctx, "handover.forget", func(tx *sqlitedb.Tx) error {
		rows, err := tx.QueryContext(ctx, `UPDATE task_handovers SET state = 'refused' WHERE `+givenUp+` RETURNING task_id`, old)
		tasks, err := store.Collect(rows, err, scanText)
		if err != nil {
			return err
		}
		for _, id := range tasks {
			if err := s.st.Notify(ctx, tx, store.Change{Kind: "task", Action: "update", ID: id}); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM task_handovers WHERE gone_at <= ?`, before); err != nil {
			return err
		}
		return files.Sweep(ctx, tx)
	})
}

// followClosed looks for files of tasks that SpaceMan has finished with: control
// there may still hand one over, or take one back.
func (s *Service) followClosed(ctx context.Context, l *look) error {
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
	// One that answers with an error is looked at again in its turn, and does not
	// hold up the others.
	var failed error
	for _, o := range list {
		item, err := l.c.InboxItem(ctx, o.space, o.item)
		// Not found: deleted, or filed with another token. What is here stays.
		if err == nil {
			if err := s.listed(ctx, l, o.taskID, o.item, item); err != nil {
				return err
			}
		}
		if err := s.st.Tx(ctx, "handover.looked", func(tx *sqlitedb.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE deliveries SET checked_at = ? WHERE id = ?`, tx.NowMillis(), o.id)
			return err
		}); err != nil {
			return err
		}
		status := spaceman.Status(err)
		if err == nil || status == http.StatusNotFound {
			continue
		}
		if failed == nil {
			failed = spaces.Upstream(err)
		}
		// SpaceMan is away, or wants to be left alone: the others would fare no
		// better.
		var network net.Error
		if errors.As(err, &network) || errors.Is(err, context.DeadlineExceeded) || status == http.StatusUnauthorized || status == http.StatusTooManyRequests {
			break
		}
	}
	return failed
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
	size, handedOver                                int64
	attempts, wrong                                 int
	seen                                            time.Time
}

// errTakenBack: the file stopped being wanted while it was fetched.
var errTakenBack = errors.New("taken back") //nolint:gochecknoglobals // sentinel

// FetchNext takes in the handed-over file that is due longest, and reports
// whether there was one. A file that is here is not fetched again.
func (s *Service) FetchNext(ctx context.Context) (bool, error) {
	if err := s.forget(ctx); err != nil {
		return false, err
	}
	var w waiting
	var seen int64
	err := s.st.Read().QueryRowContext(ctx, `SELECT h.task_id, h.attachment_id, h.name, h.sha256, h.size, h.attempts, h.wrong, h.seen_at, t.space_id, d.upstream_space, h.handed_over_at
		FROM task_handovers h JOIN tasks t ON t.id = h.task_id JOIN deliveries d ON d.task_id = t.id AND d.revision = t.approved_revision
		WHERE h.state = 'waiting' AND h.gone_at IS NULL AND h.missed = 0 AND h.next_attempt_at <= ? ORDER BY h.next_attempt_at, h.seen_at, h.attachment_id LIMIT 1`, time.Now().UnixMilli()).
		Scan(&w.task, &w.attachment, &w.name, &w.sha256, &w.size, &w.attempts, &w.wrong, &seen, &w.space, &w.upstream, &w.handedOver)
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
	wrong := 0
	if errors.Is(err, files.ErrNotAsSaid) {
		wrong = 1
	}
	// Nothing there: only the next look can say whether it still is to be had.
	missed := spaceman.Status(err) == http.StatusNotFound
	if state == handWaiting && time.Since(w.seen) > giveUp {
		// If SpaceMan still lists it, it has one more try, but not before then.
		state, wait = handRefused, newRound
	}
	// A file that was handed over anew meanwhile starts afresh: what failed was
	// the download before that.
	if serr := s.st.Tx(ctx, "handover.failed", func(tx *sqlitedb.Tx) error {
		changed, err := store.Changed(ctx, tx, `UPDATE task_handovers SET state = ?, reason = ? WHERE task_id = ? AND attachment_id = ? AND handed_over_at = ? AND (state <> ? OR reason <> ?)`,
			state, why, w.task, w.attachment, w.handedOver, state, why)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE task_handovers SET attempts = attempts + 1, wrong = wrong + ?, missed = ?, next_attempt_at = ? WHERE task_id = ? AND attachment_id = ? AND handed_over_at = ?`,
			wrong, missed, tx.Now().Add(wait).UnixMilli(), w.task, w.attachment, w.handedOver); err != nil || !changed {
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
		// It may be a page that a proxy sent instead: a few tries before it is
		// refused.
		if w.wrong < len(wrongWaits) {
			return handWaiting, "What SpaceMan sent is not the file it announced. SpaceMate tries again.", wrongWaits[w.wrong], nil
		}
		return handRefused, "What SpaceMan sent is not the file it announced.", 0, nil
	case errors.Is(err, spaces.ErrNotConnected):
		return handWaiting, "SpaceMan is not set up under Settings.", time.Minute, nil
	case errors.As(err, &answer):
		wait = min(notNow, max(backoff(w.attempts), answer.RetryAfter))
		switch answer.Status {
		case http.StatusNotFound, http.StatusForbidden:
			// To a token that may not, SpaceMan says that there is nothing.
			return handWaiting, "SpaceMan did not give this file: the inbox token needs the permission attachment:read_own, or the file is no longer available there. SpaceMate tries again if SpaceMan still lists it.", notNow, nil
		case http.StatusUnauthorized:
			return handWaiting, "SpaceMan refused the inbox token.", wait, nil
		}
		return handWaiting, fmt.Sprintf("SpaceMan answered %d. SpaceMate tries again.", answer.Status), wait, nil
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network), errors.Is(err, io.ErrUnexpectedEOF):
		return handWaiting, "The file did not arrive from SpaceMan. SpaceMate tries again.", min(notNow, backoff(w.attempts)), nil
	}
	return handWaiting, "It could not be taken in. SpaceMate tries again.", notNow, err
}

// wrongWaits are the pauses after a download that was not the file.
//
//nolint:gochecknoglobals // read-only
var wrongWaits = [...]time.Duration{time.Minute, 10 * time.Minute, time.Hour}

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
	if err := s.st.Read().QueryRowContext(ctx, `SELECT count(*) FROM task_handovers WHERE task_id = ? AND state = 'stored' AND gone_at IS NULL`, w.task).Scan(&has); err != nil {
		return err
	}
	if has >= cfg.TaskFiles {
		return errTooMany
	}
	stored := func(tx *sqlitedb.Tx, file string) error {
		ok, err := store.Changed(ctx, tx, `UPDATE task_handovers SET state = 'stored', reason = '', file_id = ? WHERE task_id = ? AND attachment_id = ? AND state = 'waiting' AND gone_at IS NULL AND sha256 = ?`, file, w.task, w.attachment, w.sha256)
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
