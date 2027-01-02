package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/settings"
)

// More states of a file, of those a chat platform announces.
const (
	Waiting = "waiting" // not fetched yet
	Refuse  = "refused" // not taken
	Failed  = "failed"  // could not be fetched
)

// More reasons why a file is not taken.
const (
	ReasonTooMany    = "too_many"       // files in one message
	ReasonThread     = "thread_limit"   // too much in the discussion
	ReasonPlatform   = "platform_limit" // the platform does not give it to a bot
	ReasonExternal   = "external"       // it is not at the platform
	ReasonPermission = "no_permission"  // the platform does not let SpaceMate open it
	ReasonGone       = "gone"
	ReasonSlow       = "too_slow"
	ReasonFailed     = "not_fetched"
)

// Announced is a file that a chat platform says a message has.
type Announced struct {
	ID   string // the platform's own, so that reading a message again finds the same file
	Ref  string // where the adapter fetches it. It is stored until then, and never returned.
	Name string
	Size int64
	// Reason says why it is not even tried; empty: it can be fetched.
	Reason string
}

// Announce hangs files on a message before their content is there. What the
// message has already stays as it is. by pays for them with their limit.
func Announce(ctx context.Context, tx *sqlitedb.Tx, message int64, by, source string, list []Announced) error {
	if len(list) == 0 {
		return nil
	}
	cfg, err := settings.Files.Get(ctx, tx)
	if err != nil {
		return err
	}
	var has int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM message_files WHERE message = ?`, message).Scan(&has); err != nil {
		return err
	}
	for _, a := range list {
		var known bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM message_files WHERE message = ? AND external_id = ?)`, message, a.ID).Scan(&known); err != nil {
			return err
		}
		if known {
			continue
		}
		id, err := ulid.NewPrefixed("fil")
		if err != nil {
			return err
		}
		switch {
		case a.Reason != "":
		case has >= cfg.MessageFiles:
			a.Reason = ReasonTooMany
		case a.Size > int64(cfg.FileMB)*mb:
			a.Reason = ReasonTooLarge
		}
		state := Waiting
		if a.Reason != "" {
			state, a.Ref = Refuse, ""
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO files (id, name, size, state, reason, source, source_ref, added_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, cleanName(a.Name), max(a.Size, 0), state, a.Reason, source, a.Ref, by, tx.NowMillis()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO message_files (message, file_id, position, external_id) VALUES (?, ?, ?, ?)`, message, id, has, a.ID); err != nil {
			return err
		}
		has++
	}
	return nil
}

// NotTaken is an error of a fetch that trying again cannot repair, with one of
// the reasons above.
type NotTaken struct {
	Reason string
	Err    error
}

func (e NotTaken) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Reason
}
func (e NotTaken) Unwrap() error { return e.Err }

const (
	// tries is how often a file is fetched when the platform has trouble.
	tries = 3
	// fetching is the one who takes room for downloads from platforms. So as
	// many run at once as one person may upload.
	fetching = "platform"
)

//nolint:gochecknoglobals // sentinel
var errOver = errors.New("the file is larger than the limit")

// capped fails when more than left bytes are written.
type capped struct {
	w    io.Writer
	left int64
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if int64(len(p)) > c.left {
		c.over = true
		return 0, errOver
	}
	c.left -= int64(len(p))
	return c.w.Write(p)
}

// Take fetches a waiting file with get, which writes what is at ref, and stores
// it. The caller has checked that the person who asked for it may. ctx must have a
// deadline. When a file is not taken, that is stored with the reason, and the
// error says why, for the log. Only when ctx is canceled the file goes on waiting.
func (s *Service) Take(ctx context.Context, id string, get func(ctx context.Context, ref string, w io.Writer) error) error {
	err := s.take(ctx, id, get)
	if err == nil || errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	state, reason := Failed, ReasonFailed
	var refused *Refused
	var no NotTaken
	switch {
	case errors.As(err, &refused):
		state, reason = Refuse, refused.Reason
	case errors.As(err, &no):
		reason = no.Reason
		if reason == ReasonExternal || reason == ReasonPlatform {
			state = Refuse
		}
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		reason = ReasonSlow
	}
	return errors.Join(err, s.Leave(context.WithoutCancel(ctx), id, state, reason))
}

// Leave says that a waiting file is not taken.
func (s *Service) Leave(ctx context.Context, id, state, reason string) error {
	return s.st.Tx(ctx, "files.leave", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE files SET state = ?, reason = ?, source_ref = '' WHERE id = ? AND state = 'waiting'`, state, reason, id)
		return err
	})
}

func (s *Service) take(ctx context.Context, id string, get func(ctx context.Context, ref string, w io.Writer) error) error {
	var ref, by, name string
	if err := s.st.Read().QueryRowContext(ctx, `SELECT source_ref, added_by, name FROM files WHERE id = ? AND state = 'waiting'`, id).Scan(&ref, &by, &name); err != nil {
		return err
	}
	cfg, err := settings.Files.Get(ctx, s.st.Read())
	if err != nil {
		return err
	}
	// What a platform says about the size is not trusted, so there must be room
	// for the largest.
	most := int64(cfg.FileMB) * mb
	free, err := s.uploads.wait(ctx, fetching, most)
	if err != nil {
		return err
	}
	defer free()
	body, err := s.temporary()
	if err != nil {
		return err
	}
	defer discard(body)
	var n int64
	for try := 1; ; try++ {
		if _, err = body.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err = body.Truncate(0); err != nil {
			return err
		}
		w := &capped{w: body, left: most}
		err = get(ctx, ref, w)
		n = most - w.left
		var no NotTaken
		var known *apperr.Error
		if w.over {
			return tooLarge(cfg)
		}
		if err == nil {
			break
		}
		if errors.As(err, &no) || errors.As(err, &known) || try == tries || ctx.Err() != nil {
			return err
		}
		pause := time.Duration(try) * time.Second / 2
		var later interface{ RetryAfter() time.Duration }
		if errors.As(err, &later) {
			pause = max(pause, later.RetryAfter())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = s.keep(ctx, origin{waiting: id}, by, name, n, body)
	return err
}

// Import is a file that another system has, as it describes it.
type Import struct {
	Source string // which system
	By     string // who pays for it with their limit
	Name   string
	Size   int64
	SHA256 string
}

// ErrNotAsSaid says that what came is not what was described.
var ErrNotAsSaid = errors.New("the content is not what was announced")

// Import fetches a file with get, which writes its content, and stores it
// under the same limits as an upload. use hangs it on what keeps it, in the same
// transaction. ctx must have a deadline. The error is a *Refused when a limit
// does not allow the file, and then get may not have been called.
func (s *Service) Import(ctx context.Context, in Import, get func(ctx context.Context, w io.Writer) error, use func(tx *sqlitedb.Tx, id string) error) error {
	cfg, err := settings.Files.Get(ctx, s.st.Read())
	if err != nil {
		return err
	}
	if in.Size > int64(cfg.FileMB)*mb {
		return tooLarge(cfg)
	}
	// Asked first, so that nothing is fetched that could not be stored.
	if err := room(ctx, s.st.Read(), cfg, in.By, in.Size, 0, time.Now()); err != nil {
		return err
	}
	free, err := s.uploads.wait(ctx, in.Source, max(in.Size, mb))
	if err != nil {
		return err
	}
	defer free()
	body, err := s.temporary()
	if err != nil {
		return err
	}
	defer discard(body)
	sum := sha256.New()
	w := &capped{w: io.MultiWriter(body, sum), left: in.Size}
	err = get(ctx, w)
	switch {
	case w.over:
		return ErrNotAsSaid
	case err != nil:
		return err
	case w.left != 0 || hex.EncodeToString(sum.Sum(nil)) != in.SHA256:
		return ErrNotAsSaid
	}
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = s.keep(ctx, origin{source: in.Source, use: use}, in.By, in.Name, in.Size, body)
	return err
}

// TransferTime is how long fetching a file of size bytes may take.
func TransferTime(size int64) time.Duration { return transferTime(size) }

// CleanName makes a name that somebody else chose safe to show and to store.
func CleanName(name string) string { return cleanName(name) }
