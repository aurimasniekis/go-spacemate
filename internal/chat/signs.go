package chat

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// While a question to a project's space waits, the message of whoever asked has
// a sign. It is what the database says, so it is also right after a restart. It
// is only a sign: it allows nothing, and nothing waits for it.

// Signer is a platform that can put such a sign on a message. On another one
// nothing is shown.
type Signer interface {
	// SignAt names the message of a request; false: it has none that can be
	// marked.
	SignAt(in Incoming) (Posted, bool)
	// Sign puts the sign on a message, or takes it away. A PermanentError says
	// that trying again does not help.
	Sign(ctx context.Context, on Posted, waiting bool) error
}

const (
	signFor = 10 * time.Second
	// signPause is how long after a failure a sign is tried again, at first; it
	// doubles up to signPauseMost.
	signPause     = time.Second
	signPauseMost = 10 * time.Minute
)

// signAt is where the sign of a request's question goes; empty: nowhere.
func (s *Service) signAt(in Incoming) string {
	p, ok := s.platforms[in.Platform].(Signer)
	// A command and a shortcut are not a message of their person.
	if !ok || in.To.Ephemeral || in.Alone || in.Until != "" {
		return ""
	}
	on, ok := p.SignAt(in)
	if !ok {
		return ""
	}
	return on.key()
}

// signRetry is when a sign that failed is tried again.
type signRetry struct {
	at    time.Time
	pause time.Duration
}

// showSigns keeps the signs as the questions are, until ctx ends.
func (s *Service) showSigns(ctx context.Context) {
	failed := map[string]signRetry{}
	for ctx.Err() == nil {
		wait, err := s.sign(ctx, failed)
		if err != nil && ctx.Err() == nil {
			s.log.Error("show which questions wait", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-s.wakeSigns:
		case <-time.After(wait):
		}
	}
}

// sign puts on and takes away what is due, and says how long until more is.
func (s *Service) sign(ctx context.Context, failed map[string]signRetry) (time.Duration, error) {
	type due struct {
		id, on  string
		waiting bool
	}
	rows, err := s.st.Read().QueryContext(ctx, `SELECT id, sign_message, state IN ('asking', 'waiting') FROM space_questions
		WHERE sign_message <> '' AND signed <> CASE WHEN state IN ('asking', 'waiting') THEN 2 ELSE 0 END`)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (d due, err error) { return d, r.Scan(&d.id, &d.on, &d.waiting) })
	if err != nil {
		return idle, err
	}
	wait := idle
	for _, d := range list {
		if r, ok := failed[d.id]; ok && time.Until(r.at) > 0 {
			wait = min(wait, time.Until(r.at))
			continue
		}
		// Noted before: a platform may put a sign there and fail to say so, and
		// it is taken away all the same.
		if d.waiting {
			if err := s.signed(ctx, d.id, 1); err != nil {
				return idle, err
			}
		}
		err := s.mark(ctx, d.on, d.waiting)
		var never PermanentError
		if err != nil && !errors.As(err, &never) {
			r := failed[d.id]
			r.pause = min(max(2*r.pause, signPause), signPauseMost)
			r.at = time.Now().Add(r.pause)
			failed[d.id], wait = r, min(wait, r.pause)
			continue
		}
		delete(failed, d.id)
		if err != nil {
			s.log.Warn("a waiting question is not shown as it is", "question", d.id, "error", secret.Cause(err))
		}
		// Also after a failure for good: there is nothing left to try.
		is := 0
		if d.waiting {
			is = 2
		}
		if err := s.signed(ctx, d.id, is); err != nil {
			return idle, err
		}
		kick(s.wakeSigns) // it may have ended meanwhile
	}
	return wait, nil
}

func (s *Service) signed(ctx context.Context, question string, is int) error {
	_, err := s.st.Write().ExecContext(ctx, `UPDATE space_questions SET signed = ? WHERE id = ?`, is, question)
	return err
}

func (s *Service) mark(ctx context.Context, key string, waiting bool) error {
	p := strings.SplitN(key, ":", 4)
	if len(p) != 4 {
		return PermanentError{Err: errors.New("no message is named")}
	}
	signer, ok := s.platforms[p[0]].(Signer)
	if !ok {
		return PermanentError{Err: errors.New("the platform shows no sign")}
	}
	ctx, cancel := context.WithTimeout(ctx, signFor)
	defer cancel()
	return signer.Sign(ctx, Posted{p[0], p[1], p[2], p[3]}, waiting)
}
