// Package files keeps the files of conversations and tasks: it finds out what
// they are, removes location data and credentials where it can, holds the
// limits, and deletes what nobody needs. Only this package knows where the
// content is.
//
// Who may see a file is not decided here. A file hangs on a message or a task,
// and whoever may open that may open the file.
package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"runtime/debug"
	"slices"
	"sync/atomic"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"
	"golang.org/x/sync/semaphore"

	"github.com/aurimasniekis/go-spacemate/internal/httpapi"
	"github.com/aurimasniekis/go-spacemate/internal/modules"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/storage"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Kinds: what may be done with a file.
const (
	Image = "image" // shown inline, and given to the assistant
	Text  = "text"  // read by the assistant; a download for people
	Other = "other" // only ever a download, and never looked into
)

// States of a file.
const (
	Stored  = "stored"
	Removed = "removed" // its content is gone, its name is still shown
)

// File is what is known about a file.
type File struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	MediaType      string    `json:"media_type" doc:"From the content; only for an image is it certain"`
	Kind           string    `json:"kind" enum:"image,text,other"`
	Size           int64     `json:"size"`
	SHA256         string    `json:"sha256"`
	Width          int       `json:"width" doc:"Of an image, the right way up"`
	Height         int       `json:"height"`
	State          string    `json:"state" enum:"waiting,stored,refused,failed,removed"`
	Reason         string    `json:"reason" doc:"Why it was not taken, or why an image is only a download"`
	Checked        bool      `json:"checked" doc:"Location data or credentials were looked for and removed. Only done for JPEG, PNG, WebP and plain text, and not said of a text that may still hold a part of a private key."`
	SecretsRemoved int       `json:"secrets_removed" doc:"How many credentials were removed from the text"`
	CreatedAt      time.Time `json:"created_at"`
}

const columns = `id, name, media_type, kind, size, sha256, width, height, state, reason, checked, secrets_removed, created_at FROM files`

func scan(row func(...any) error) (f File, err error) {
	var at int64
	err = row(&f.ID, &f.Name, &f.MediaType, &f.Kind, &f.Size, &f.SHA256, &f.Width, &f.Height, &f.State, &f.Reason, &f.Checked, &f.SecretsRemoved, &at)
	f.CreatedAt = sqlitedb.FromMillis(at)
	return f, err
}

// Reasons why a file is not taken.
const (
	ReasonTooLarge = "too_large"
	ReasonFull     = "full"
	ReasonPerson   = "person_limit"
)

// Refused is why a file is not taken, for the program and in words.
type Refused struct {
	Reason string
	err    *apperr.Error
}

func (e *Refused) Error() string { return e.err.Error() }
func (e *Refused) Unwrap() error { return e.err }

func refuse(reason string, code apperr.Code, format string, args ...any) error {
	return &Refused{reason, apperr.New(code, format, args...)}
}

// unusedFor is how long an upload waits to be used.
const unusedFor = 24 * time.Hour

const mb = 1 << 20

// Service stores files.
type Service struct {
	st *store.Store
	// These bound the memory, see memory.go. decoding lets one image at a time
	// be opened and stored, and cleaning one text at a time be cleaned, so that
	// a text does not wait for an image.
	decoding, cleaning chan struct{}
	reading            *semaphore.Weighted // bytes of all uploads in memory
	unused             atomic.Int64        // bytes that wait for the garbage collector
}

// New returns the service.
func New(st *store.Store) *Service {
	return &Service{st: st, decoding: make(chan struct{}, 1), cleaning: make(chan struct{}, 1), reading: semaphore.NewWeighted(readingBytes)}
}

// Save stores what somebody uploads. Until it is used it belongs to by, an
// account or, for a person without one, a chat identity. size is at least as
// many bytes as r has, or -1 when nobody knows. The error is a *Refused when a
// limit does not allow the file.
//
// Save waits while other uploads fill the memory set aside for them, first come,
// first served, and reads nothing until then. The room is taken for size bytes
// before the first is read, and until the file is stored. So whoever announces
// much and sends nothing keeps the others out: the caller must set a deadline
// for r.
func (s *Service) Save(ctx context.Context, by, name string, size int64, r io.Reader) (f File, err error) {
	cfg, err := settings.Files.Get(ctx, s.st.Read())
	if err != nil {
		return f, err
	}
	most := int64(cfg.FileMB) * mb
	if size > most {
		return f, tooLarge(cfg)
	}
	if size < 0 {
		size = most
	}
	// Even a tiny upload counts as 1 MB, so that their number is bounded too.
	held := min(max(size, mb), readingBytes)
	if err := s.reading.Acquire(ctx, held); err != nil {
		return f, err
	}
	defer func() {
		// First, or the next upload would come on top of this one.
		s.used(held)
		s.reading.Release(held)
	}()
	return s.save(ctx, cfg, by, name, size, r)
}

// used says that n bytes are not needed any more. The garbage collector would
// let them pile up to as much as is in use, so they are given back in time.
func (s *Service) used(n int64) {
	if s.unused.Add(n) >= freeAbove {
		s.unused.Store(0)
		debug.FreeOSMemory()
	}
}

// slot waits until nobody else has the slot. free gives it back.
func slot(ctx context.Context, c chan struct{}) (free func(), err error) {
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func tooLarge(cfg settings.FilesValues) error {
	return refuse(ReasonTooLarge, apperr.CodeTooLarge, "a file may have at most %d MB", cfg.FileMB)
}

// save reads, checks and stores a file of at most size bytes.
func (s *Service) save(ctx context.Context, cfg settings.FilesValues, by, name string, size int64, r io.Reader) (f File, err error) {
	// The buffer has its full size at once: growing would need up to three
	// times as much. ReadFrom wants some room even at the end.
	buf := bytes.NewBuffer(make([]byte, 0, size+1+max(slack, bytes.MinRead)))
	if _, err := buf.ReadFrom(io.LimitReader(r, size+1)); err != nil {
		return f, err
	}
	b := buf.Bytes()
	switch {
	case int64(len(b)) > int64(cfg.FileMB)*mb:
		return f, tooLarge(cfg)
	case int64(len(b)) > size:
		return f, apperr.New(apperr.CodeInvalid, "the file is larger than announced")
	}
	// Asked now to save the work, and again below, where it counts.
	if err := room(ctx, s.st.Read(), cfg, by, int64(len(b)), 0, time.Now()); err != nil {
		return f, err
	}
	if _, ok := imageFormat(b); ok {
		// Until it is stored, or the previews of many would add up.
		free, err := slot(ctx, s.decoding)
		if err != nil {
			return f, err
		}
		defer free()
	}
	c, err := s.check(ctx, b)
	if err != nil {
		return f, err
	}
	id, err := ulid.NewPrefixed("fil")
	if err != nil {
		return f, err
	}
	sum := sha256.Sum256(c.content)
	err = s.st.Tx(ctx, "files.save", func(tx *sqlitedb.Tx) error {
		// There is one writer, so nobody else takes the room in between.
		cfg, err := settings.Files.Get(ctx, tx)
		if err != nil {
			return err
		}
		if err := room(ctx, tx, cfg, by, int64(len(c.content)), int64(len(c.preview)), tx.Now()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO files (id, name, media_type, kind, size, preview_size, sha256, width, height, state, reason, checked, secrets_removed, source, added_by, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'stored', ?, ?, ?, 'web', ?, ?, ?)`, id, cleanName(name), c.mediaType, c.kind, len(c.content), len(c.preview), hex.EncodeToString(sum[:]),
			c.width, c.height, c.reason, c.clean, c.secrets, by, tx.NowMillis(), tx.Now().Add(unusedFor).UnixMilli()); err != nil {
			return err
		}
		if c.content == nil {
			c.content = []byte{} // an empty file; nil would be NULL
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO file_contents (file_id, preview, content) VALUES (?, ?, ?)`, id, c.preview, c.content); err != nil {
			return err
		}
		f, err = get(ctx, tx, id)
		return err
	})
	return f, err
}

// check checks what was read into b, and leaves the content in the same place.
// For an image the caller has the slot.
func (s *Service) check(ctx context.Context, b []byte) (checked, error) {
	if _, ok := imageFormat(b); !ok {
		free, err := slot(ctx, s.cleaning)
		if err != nil {
			return checked{}, err
		}
		defer free()
		return check(b), nil
	}
	c := check(b)
	c.content = append(b[:0], c.content...)
	s.used(c.memory + int64(len(b)))
	return c, nil
}

// room says whether size more bytes, and a preview, fit into the limits.
func room(ctx context.Context, q settings.Querier, cfg settings.FilesValues, by string, size, previewSize int64, now time.Time) error {
	var total, person int64
	err := q.QueryRowContext(ctx, `SELECT coalesce(sum(size + preview_size), 0) FROM files WHERE state = 'stored'`).Scan(&total)
	if err != nil {
		return err
	}
	if total+size+previewSize > int64(cfg.TotalMB)*mb {
		return refuse(ReasonFull, apperr.CodeConflict, "there is no room for more files; an administrator can make some under Settings, Storage")
	}
	if cfg.PersonDailyMB == 0 {
		return nil
	}
	// Also what is gone by now: it was added.
	err = q.QueryRowContext(ctx, `SELECT coalesce(sum(size), 0) FROM files WHERE added_by = ? AND created_at > ? AND state IN ('stored', 'removed')`,
		by, now.Add(-24*time.Hour).UnixMilli()).Scan(&person)
	if err == nil && person+size > int64(cfg.PersonDailyMB)*mb {
		err = refuse(ReasonPerson, apperr.CodeRateLimited, "you may add at most %d MB of files in 24 hours; try again later", cfg.PersonDailyMB)
	}
	return err
}

//nolint:gochecknoglobals // sentinels
var (
	errNoFile = apperr.New(apperr.CodeNotFound, "no such file")
	errGone   = apperr.New(apperr.CodeNotFound, "the content of this file was removed")
)

func get(ctx context.Context, q settings.Querier, id string) (File, error) {
	f, err := scan(q.QueryRowContext(ctx, `SELECT `+columns+` WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		err = errNoFile
	}
	return f, err
}

// Content returns what is stored of a file. The caller has checked who asks.
func (s *Service) Content(ctx context.Context, id string) (b []byte, err error) {
	err = s.st.Read().QueryRowContext(ctx, `SELECT content FROM file_contents WHERE file_id = ?`, id).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		err = errGone
	}
	return b, err
}

// Preview returns a copy of an image of at most 2000 pixels, the right way up,
// and its type. It is the image itself when that is small enough.
func (s *Service) Preview(ctx context.Context, id string) (b []byte, mediaType string, err error) {
	f, err := get(ctx, s.st.Read(), id)
	if err != nil {
		return nil, "", err
	}
	if f.Kind != Image {
		return nil, "", apperr.New(apperr.CodeNotFound, "this file has no preview")
	}
	err = s.st.Read().QueryRowContext(ctx, `SELECT preview FROM file_contents WHERE file_id = ?`, id).Scan(&b)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, "", errGone
	case err != nil:
		return nil, "", err
	case b != nil:
		return b, "image/jpeg", nil
	}
	b, err = s.Content(ctx, id)
	return b, f.MediaType, err
}

// ToMessage hangs uploads on a new message, in this order. by is who writes it:
// only their own uploads that hang on nothing yet can be sent.
func ToMessage(ctx context.Context, tx *sqlitedb.Tx, message int64, by string, ids []string) error {
	cfg, err := settings.Files.Get(ctx, tx)
	if err != nil {
		return err
	}
	if len(ids) > cfg.MessageFiles {
		return apperr.New(apperr.CodeInvalid, "a message may have at most %d files", cfg.MessageFiles)
	}
	for i, id := range ids {
		ok, err := store.Changed(ctx, tx, `UPDATE files SET expires_at = NULL WHERE id = ? AND added_by = ? AND state = 'stored' AND expires_at > ?`, id, by, tx.NowMillis())
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeInvalid, "a file is not there any more; add it again")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO message_files (message, file_id, position) VALUES (?, ?, ?)`, message, id, i); err != nil {
			return err
		}
	}
	return nil
}

// ToTask makes ids the files of a task, in this order. The caller has checked
// that by may use those that are new. A task that has more files than the limit
// allows today keeps them.
func ToTask(ctx context.Context, tx *sqlitedb.Tx, task, by string, ids []string) error {
	cfg, err := settings.Files.Get(ctx, tx)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT file_id FROM task_files WHERE task_id = ?`, task)
	had, err := store.Collect(rows, err, scanID)
	if err != nil {
		return err
	}
	if len(ids) > cfg.TaskFiles && len(ids) > len(had) {
		return apperr.New(apperr.CodeInvalid, "a task may have at most %d files", cfg.TaskFiles)
	}
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			return apperr.New(apperr.CodeInvalid, "a file is there twice")
		}
		if slices.Contains(had, id) {
			if _, err := tx.ExecContext(ctx, `UPDATE task_files SET position = ? WHERE task_id = ? AND file_id = ?`, i, task, id); err != nil {
				return err
			}
			continue
		}
		ok, err := store.Changed(ctx, tx, `UPDATE files SET expires_at = NULL WHERE id = ? AND state = 'stored' AND (expires_at IS NULL OR expires_at > ?)`, id, tx.NowMillis())
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeInvalid, "a file is not there any more; add it again")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_files (task_id, file_id, position, added_by) VALUES (?, ?, ?, ?)`, task, id, i, by); err != nil {
			return err
		}
	}
	for _, id := range had {
		if !slices.Contains(ids, id) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM task_files WHERE task_id = ? AND file_id = ?`, task, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func scanID(r *sql.Rows) (id string, err error) { err = r.Scan(&id); return id, err }

// references are the tables that keep a file. A test compares them with the
// schema.
//
//nolint:gochecknoglobals // read-only
var references = []string{"message_files", "task_files", "delivery_files"}

// batch is how many files one transaction deletes, so that others can write in
// between.
const batch = 20

// Sweep deletes every file that nothing refers to, but not an upload that may
// still be used. Whoever deletes a conversation calls it in the same
// transaction.
func Sweep(ctx context.Context, tx *sqlitedb.Tx) error {
	_, err := sweep(ctx, tx, -1)
	return err
}

func sweep(ctx context.Context, tx *sqlitedb.Tx, limit int) (int64, error) {
	unused := ""
	for _, t := range references {
		unused += ` AND NOT EXISTS (SELECT 1 FROM ` + t + ` r WHERE r.file_id = files.id)`
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM files WHERE id IN (SELECT id FROM files WHERE (expires_at IS NULL OR expires_at <= ?)`+unused+` LIMIT ?)`, tx.NowMillis(), limit)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Retain removes the content of the files of tasks that were closed more than
// days ago, unless days is 0, and then sweeps.
func (s *Service) Retain(ctx context.Context, days int) error {
	var err error
	if days > 0 {
		// A file that a message shows stays as long as the message.
		_, err = s.remove(ctx, "files.retain", `EXISTS (SELECT 1 FROM task_files r WHERE r.file_id = files.id) AND NOT EXISTS (SELECT 1 FROM message_files r WHERE r.file_id = files.id)
			AND NOT EXISTS (SELECT 1 FROM task_files r JOIN tasks t ON t.id = r.task_id WHERE r.file_id = files.id AND (t.closed_at IS NULL OR t.closed_at >= ?)) AND `+sent, time.Now().AddDate(0, 0, -days).UnixMilli())
	}
	for {
		var n int64
		serr := s.st.Tx(ctx, "files.sweep", func(tx *sqlitedb.Tx) (err error) {
			n, err = sweep(ctx, tx, batch)
			return err
		})
		if serr != nil || n < batch {
			return errors.Join(err, serr)
		}
	}
}

const (
	// sent: no delivery to SpaceMan still needs the file.
	sent = `NOT EXISTS (SELECT 1 FROM delivery_files r JOIN deliveries d ON d.id = r.delivery_id WHERE r.file_id = files.id AND d.state <> 'delivered')`
	// cleanable is what an administrator may remove.
	cleanable = `created_at < ? AND expires_at IS NULL AND NOT EXISTS (SELECT 1 FROM task_files r JOIN tasks t ON t.id = r.task_id WHERE r.file_id = files.id AND t.closed_at IS NULL) AND ` + sent
)

// remove deletes the content of the stored files that fit the condition where,
// and keeps their names.
func (s *Service) remove(ctx context.Context, name, where string, args ...any) (sum storage.Amount, err error) {
	for {
		n := 0
		err := s.st.Tx(ctx, name, func(tx *sqlitedb.Tx) error {
			rows, err := tx.QueryContext(ctx, `SELECT id FROM files WHERE state = 'stored' AND `+where+` LIMIT ?`, append(slices.Clone(args), batch)...)
			ids, err := store.Collect(rows, err, scanID)
			if err != nil {
				return err
			}
			var a storage.Amount
			for _, id := range ids {
				var size int64
				if err := tx.QueryRowContext(ctx, `SELECT size + preview_size FROM files WHERE id = ?`, id).Scan(&size); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE files SET state = 'removed', preview_size = 0 WHERE id = ?`, id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM file_contents WHERE file_id = ?`, id); err != nil {
					return err
				}
				a.Count, a.Bytes = a.Count+1, a.Bytes+size
			}
			n = len(ids)
			tx.AfterCommit(func() { sum.Count, sum.Bytes = sum.Count+a.Count, sum.Bytes+a.Bytes })
			return nil
		})
		if err != nil || n < batch {
			return sum, err
		}
	}
}

// Module returns the settings and the storage of files.
func (s *Service) Module() modules.Module {
	return modules.Module{
		ID:         "files",
		Operations: func(ops *httpapi.Operations) { httpapi.AddSettings(ops, s.st, settings.Files, nil) },
		Settings:   []settings.Raw{settings.Files},
		Storage:    []storage.Category{s.category()},
	}
}

func (s *Service) category() storage.Category {
	return storage.Category{
		ID: "files", Label: "Files",
		Description: "Files of conversations and tasks. A cleanup leaves those of open tasks, and the names of all.",
		Usage: func(ctx context.Context) (u storage.Usage, err error) {
			var oldest int64
			err = s.st.Read().QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size + preview_size), 0), coalesce(min(created_at), 0) FROM files WHERE state = 'stored'`).Scan(&u.Count, &u.Bytes, &oldest)
			if oldest > 0 {
				u.OldestAt = sqlitedb.FromMillis(oldest)
			}
			return u, err
		},
		Due: func(ctx context.Context, before time.Time) (a storage.Amount, err error) {
			err = s.st.Read().QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size + preview_size), 0) FROM files WHERE state = 'stored' AND `+cleanable, before.UnixMilli()).Scan(&a.Count, &a.Bytes)
			return a, err
		},
		Clean: func(ctx context.Context, before time.Time) (storage.Amount, error) {
			return s.remove(ctx, "files.clean", cleanable, before.UnixMilli())
		},
	}
}
