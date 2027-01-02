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
	"fmt"
	"io"
	"net/http"
	"reflect"
	"runtime/debug"
	"slices"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/mcpserver"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"
	"golang.org/x/sync/semaphore"

	"github.com/aurimasniekis/go-spacemate/internal/httpapi"
	"github.com/aurimasniekis/go-spacemate/internal/identity"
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

// Named is a file as a revision of a task remembers it, also when the file is
// gone.
type Named struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

const (
	fields  = `id, name, media_type, kind, size, sha256, width, height, state, reason, checked, secrets_removed, created_at`
	columns = fields + ` FROM files`
)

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
	// loading lets one file at a time be read back from the database.
	loading            chan struct{}
	uploads, downloads *share
	dir                string // for temporary files
	// downloadTime is transferTime; a test shortens it.
	downloadTime func(size int64) time.Duration
}

// New returns the service. dir is where files are while they come in and go
// out; empty: the system's directory for temporary files.
func New(st *store.Store, dir string) *Service {
	return &Service{st: st, decoding: make(chan struct{}, 1), cleaning: make(chan struct{}, 1), reading: semaphore.NewWeighted(readingBytes),
		loading: make(chan struct{}, 1), uploads: newShare(uploadsOfOne, uploadBytes, uploadBytes), downloads: newShare(0, downloadBytesOfOne, downloadBytes), dir: dir, downloadTime: transferTime}
}

// Save stores what somebody uploads. Until it is used it belongs to by, an
// account or, for a person without one, a chat identity. size is at least as
// many bytes as r has, or -1 when nobody knows. The error is a *Refused when a
// limit does not allow the file.
//
// The upload route reads r from a temporary file. Save waits while other uploads fill the memory set aside for them, first come,
// first served, and reads nothing until then. The room is taken for size bytes
// before the first is read, and until the file is stored. So a reader that is
// slow keeps the others out: give it one that is not, or set a deadline for it.
func (s *Service) Save(ctx context.Context, by, name string, size int64, r io.Reader) (f File, err error) {
	return s.keep(ctx, origin{}, by, name, size, r)
}

// origin is where content that is not uploaded comes from.
type origin struct {
	waiting string // the file that a chat platform announced
	// source and use are set for a file of another system: use hangs it on
	// what keeps it, in the transaction that stores it.
	source string
	use    func(tx *sqlitedb.Tx, id string) error
}

// keep stores content as a new file, or as the file that a chat platform
// announced.
func (s *Service) keep(ctx context.Context, from origin, by, name string, size int64, r io.Reader) (f File, err error) {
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
	return s.save(ctx, cfg, from, by, name, size, r)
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
func (s *Service) save(ctx context.Context, cfg settings.FilesValues, from origin, by, name string, size int64, r io.Reader) (f File, err error) {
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
		source, expires := "web", any(tx.Now().Add(unusedFor).UnixMilli())
		if from.use != nil {
			source, expires = from.source, nil
		}
		if from.waiting != "" {
			id = from.waiting
			ok, err := store.Changed(ctx, tx, `UPDATE files SET media_type = ?, kind = ?, size = ?, preview_size = ?, sha256 = ?, width = ?, height = ?, state = 'stored', reason = ?, checked = ?, secrets_removed = ?,
				source_ref = '' WHERE id = ? AND state = 'waiting'`, c.mediaType, c.kind, len(c.content), len(c.preview), hex.EncodeToString(sum[:]), c.width, c.height, c.reason, c.clean, c.secrets, id)
			if err != nil {
				return err
			}
			if !ok {
				return errNoFile
			}
		} else if _, err := tx.ExecContext(ctx, `INSERT INTO files (id, name, media_type, kind, size, preview_size, sha256, width, height, state, reason, checked, secrets_removed, source, added_by, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'stored', ?, ?, ?, ?, ?, ?, ?)`, id, cleanName(name), c.mediaType, c.kind, len(c.content), len(c.preview), hex.EncodeToString(sum[:]),
			c.width, c.height, c.reason, c.clean, c.secrets, source, by, tx.NowMillis(), expires); err != nil {
			return err
		}
		if c.content == nil {
			c.content = []byte{} // an empty file; nil would be NULL
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO file_contents (file_id, preview, content) VALUES (?, ?, ?)`, id, c.preview, c.content); err != nil {
			return err
		}
		if from.use != nil {
			if err := from.use(tx, id); err != nil {
				return err
			}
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

// InConversation returns a file that a message of the conversation shows.
func (s *Service) InConversation(ctx context.Context, conversation, id string) (File, error) {
	return s.in(ctx, id, `EXISTS (SELECT 1 FROM message_files mf JOIN conversation_messages m ON m.seq = mf.message WHERE mf.file_id = files.id AND m.conversation_id = ?)`, conversation)
}

// InTask returns a file of a task.
func (s *Service) InTask(ctx context.Context, task, id string) (File, error) {
	return s.in(ctx, id, `EXISTS (SELECT 1 FROM task_files tf WHERE tf.file_id = files.id AND tf.task_id = ?)`, task)
}

// HandedOver returns a file that was fetched for a task from what an agent
// handed over for its requester. Only a reviewer may see it.
func (s *Service) HandedOver(ctx context.Context, task, id string) (File, error) {
	return s.in(ctx, id, `EXISTS (SELECT 1 FROM task_handovers h WHERE h.file_id = files.id AND h.task_id = ? AND h.gone_at IS NULL)`, task)
}

// Released returns a file that a reviewer released to the requester of a task.
// Who may see the task may see it.
func (s *Service) Released(ctx context.Context, task, id string) (File, error) {
	return s.in(ctx, id, `EXISTS (SELECT 1 FROM task_release_files x JOIN task_releases l ON l.id = x.release_id WHERE x.file_id = files.id AND x.state <> 'withheld' AND l.task_id = ?)`, task)
}

// Get returns a file by its ID, whatever it hangs on. The caller has checked
// who asks.
func Get(ctx context.Context, q settings.Querier, id string) (File, error) { return get(ctx, q, id) }

func (s *Service) in(ctx context.Context, id, where, of string) (File, error) {
	f, err := scan(s.st.Read().QueryRowContext(ctx, `SELECT `+columns+` WHERE id = ? AND `+where, id, of).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		err = errNoFile
	}
	return f, err
}

// OfTask returns the files of a task in their order.
func OfTask(ctx context.Context, q settings.Querier, task string) ([]File, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+columns+` JOIN task_files tf ON tf.file_id = files.id WHERE tf.task_id = ? ORDER BY tf.position`, task)
	return store.Collect(rows, err, func(r *sql.Rows) (File, error) { return scan(r.Scan) })
}

// OfConversation returns the files of each message of a conversation, by the
// message's ID.
func OfConversation(ctx context.Context, q settings.Querier, conversation string) (map[string][]File, error) {
	rows, err := q.QueryContext(ctx, `SELECT x.external_id, `+fields+` FROM files JOIN (SELECT mf.file_id, mf.message, mf.position, m.external_id
		FROM message_files mf JOIN conversation_messages m ON m.seq = mf.message WHERE m.conversation_id = ?) x ON x.file_id = files.id ORDER BY x.message, x.position`, conversation)
	out := map[string][]File{}
	_, err = store.Collect(rows, err, func(r *sql.Rows) (struct{}, error) {
		var message string
		f, err := scan(func(to ...any) error { return r.Scan(append([]any{&message}, to...)...) })
		out[message] = append(out[message], f)
		return struct{}{}, err
	})
	return out, err
}

// Show hangs files that are stored already on a message of SpaceMate, in this
// order. The caller has checked that who reads the message may have them.
func Show(ctx context.Context, tx *sqlitedb.Tx, message int64, ids []string) error {
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO message_files (message, file_id, position) VALUES (?, ?, ?)`, message, id, i); err != nil {
			return err
		}
	}
	return nil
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
		if slices.Contains(ids[:i], id) {
			return errTwice
		}
		ok, err := store.Changed(ctx, tx, `UPDATE files SET expires_at = NULL WHERE id = ? AND added_by = ? AND state = 'stored' AND expires_at > ?`, id, by, tx.NowMillis())
		if err != nil {
			return err
		}
		if !ok {
			return refused(ctx, tx, "message_files", i, id, by)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO message_files (message, file_id, position) VALUES (?, ?, ?)`, message, id, i); err != nil {
			return err
		}
	}
	return nil
}

//nolint:gochecknoglobals // sentinel
var errTwice = apperr.New(apperr.CodeInvalid, "a file is there twice")

// What is wrong with a file of a message or task, as the message of the field
// "body.file_ids[i]" says it. The web names the file by it.
const (
	FileSent = "sent_already"
	FileGone = "not_there"
	FileUsed = "used_elsewhere"
)

// refused says why the upload at place i cannot be used for a row of the table.
func refused(ctx context.Context, tx *sqlitedb.Tx, table string, i int, id, by string) error {
	var sent, proposed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM message_files r WHERE r.file_id = files.id), EXISTS (SELECT 1 FROM task_files r WHERE r.file_id = files.id)
		FROM files WHERE id = ? AND added_by = ?`, id, by).Scan(&sent, &proposed); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	message := table == "message_files"
	text, reason := "a file is not there any more; add it again", FileGone
	switch {
	case message && sent:
		text, reason = "a file was sent already, so your message may have arrived; look at the conversation before you send again", FileSent
	case !message && proposed:
		text, reason = "a file is in a task already, so your proposal may have arrived; look at the board before you propose again", FileSent
	case proposed:
		text, reason = "a file is in a task already; add it again to send it here too", FileUsed
	case sent:
		text, reason = "a file was sent in a conversation already; add it again for the task", FileUsed
	}
	e := apperr.New(apperr.CodeInvalid, "%s", text)
	e.Fields = []apperr.FieldError{{Field: fmt.Sprintf("body.file_ids[%d]", i), Message: reason}}
	return e
}

// SentAs returns the conversation where by already said text with exactly these
// files, or "". An upload is sent once, so to send the same again is to repeat
// it: the answer of the first time was lost. With no conversation, it must have
// started one in space.
func SentAs(ctx context.Context, q settings.Querier, by, space, conversation, text string, ids []string) (string, error) {
	rows, err := q.QueryContext(ctx, `SELECT c.id, mf.file_id FROM message_files first
		JOIN conversation_messages m ON m.seq = first.message JOIN conversations c ON c.id = m.conversation_id
		JOIN message_files mf ON mf.message = m.seq
		WHERE first.file_id = ?1 AND first.position = 0 AND c.platform = 'web' AND m.author_id = ?2 AND m.content = ?3
		AND (c.id = ?4 OR ?4 = '' AND m.external_id = c.thread_id AND c.space_id = ?5) ORDER BY mf.position`, ids[0], by, text, conversation, space)
	var found string
	sent, err := store.Collect(rows, err, func(r *sql.Rows) (id string, err error) { err = r.Scan(&found, &id); return id, err })
	if err != nil || !slices.Equal(sent, ids) {
		return "", err
	}
	return found, nil
}

// MayAdd refuses ids that are neither files of the task nor unused uploads of
// by. Somebody who only knows the ID of a file cannot get at it through a task.
// conversation is the one a proposal is made in, whose files may be used too;
// it is empty when there is none.
func MayAdd(ctx context.Context, tx *sqlitedb.Tx, task, conversation, by string, ids []string) error {
	for i, id := range ids {
		var ok bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM task_files WHERE task_id = ? AND file_id = ?) OR EXISTS (SELECT 1 FROM files WHERE id = ? AND added_by = ? AND state = 'stored' AND expires_at > ?)
			OR EXISTS (SELECT 1 FROM message_files mf JOIN conversation_messages m ON m.seq = mf.message WHERE mf.file_id = ? AND m.conversation_id = ?)`,
			task, id, id, by, tx.NowMillis(), id, conversation).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return refused(ctx, tx, "task_files", i, id, by)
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
			return errTwice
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
var references = []string{"message_files", "task_files", "delivery_files", "task_handovers", "task_release_files"}

// batch is how many files one transaction deletes, so that others can write in
// between.
const batch = 20

// Sweep deletes every file that nothing refers to, but not an upload that may
// still be used. Whoever deletes a conversation or takes a file out of a task
// calls it in the same transaction.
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
		// One handed over or released long after its task was closed counts from
		// then.
		before := time.Now().AddDate(0, 0, -days).UnixMilli()
		_, err = s.remove(ctx, "files.retain", `(EXISTS (SELECT 1 FROM task_files r WHERE r.file_id = files.id) OR EXISTS (SELECT 1 FROM task_handovers r WHERE r.file_id = files.id) OR EXISTS (SELECT 1 FROM task_release_files r WHERE r.file_id = files.id))
			AND NOT EXISTS (SELECT 1 FROM message_files r WHERE r.file_id = files.id)
			AND NOT EXISTS (SELECT 1 FROM task_files r JOIN tasks t ON t.id = r.task_id WHERE r.file_id = files.id AND (t.closed_at IS NULL OR t.closed_at >= ?))
			AND NOT EXISTS (SELECT 1 FROM task_handovers r JOIN tasks t ON t.id = r.task_id WHERE r.file_id = files.id AND (t.closed_at IS NULL OR t.closed_at >= ? OR files.created_at >= ?))
			AND NOT EXISTS (SELECT 1 FROM task_release_files r JOIN task_releases l ON l.id = r.release_id JOIN tasks t ON t.id = l.task_id WHERE r.file_id = files.id AND (t.closed_at IS NULL OR t.closed_at >= ? OR l.created_at >= ?)) AND `+sent,
			before, before, before, before, before)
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
	// sent: no delivery to SpaceMan and no release on its way still needs the file.
	sent = `NOT EXISTS (SELECT 1 FROM delivery_files r JOIN deliveries d ON d.id = r.delivery_id WHERE r.file_id = files.id AND d.state <> 'delivered')
		AND NOT EXISTS (SELECT 1 FROM task_release_files r JOIN task_releases l ON l.id = r.release_id JOIN outgoing_messages o ON o.dedupe_key = 'share:' || l.id || ':' || l.posts
			WHERE r.file_id = files.id AND r.state IN ('waiting', 'sending') AND o.state IN ('pending', 'sending'))`
	// cleanable is what an administrator may remove.
	cleanable = `created_at < ? AND expires_at IS NULL AND NOT EXISTS (SELECT 1 FROM task_files r JOIN tasks t ON t.id = r.task_id WHERE r.file_id = files.id AND t.closed_at IS NULL)
		AND NOT EXISTS (SELECT 1 FROM task_handovers r JOIN tasks t ON t.id = r.task_id WHERE r.file_id = files.id AND t.closed_at IS NULL)
		AND NOT EXISTS (SELECT 1 FROM task_release_files r JOIN task_releases l ON l.id = r.release_id JOIN tasks t ON t.id = l.task_id WHERE r.file_id = files.id AND t.closed_at IS NULL) AND ` + sent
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

// Module returns the settings, the upload and the storage of files.
func (s *Service) Module() modules.Module {
	return modules.Module{
		ID:         "files",
		Operations: s.operations,
		Routes:     []modules.Route{{Pattern: "POST /files", Rule: mayUpload(), Handler: http.HandlerFunc(s.upload)}},
		Settings:   []settings.Raw{settings.Files},
		Storage:    []storage.Category{s.category()},
	}
}

// mayUpload: whoever may write a message or propose a task may add files to it.
func mayUpload() httpapi.Rule {
	return httpapi.Can(identity.AssistantUse).Or(identity.TasksPropose)
}

func (s *Service) operations(ops *httpapi.Operations) {
	httpapi.AddSettings(ops, s.st, settings.Files, nil)
	use := mayUpload()
	httpapi.Add(ops, huma.Operation{OperationID: "get-file-limits", Method: http.MethodGet, Path: "/files/limits", Summary: "How large and how many files may be", Tags: []string{"Files"},
		Extensions: map[string]any{mcpserver.ExtClass: "excluded"}}, use,
		func(ctx context.Context, _ *struct{}) (*httpapi.Body[Limits], error) {
			cfg, err := settings.Files.Get(ctx, s.st.Read())
			return httpapi.BodyOf(Limits{FileBytes: int64(cfg.FileMB) * mb, MessageFiles: cfg.MessageFiles, TaskFiles: cfg.TaskFiles}, err)
		})
	ops.Document(huma.Operation{OperationID: "upload-file", Method: http.MethodPost, Path: "/files", Summary: "Upload one file", Tags: []string{"Files"},
		Description: "The file belongs to you and is removed after 24 hours unless a message or a task uses it. Send its ID in file_ids.",
		RequestBody: &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{"multipart/form-data": {Schema: &huma.Schema{
			Type: "object", Required: []string{"file"}, Properties: map[string]*huma.Schema{"file": {Type: "string", Format: "binary"}},
		}}}},
	}, use, http.StatusCreated, reflect.TypeFor[File]())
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
