package chat

// Releases with files. They are posted in steps, each one message or one
// upload, and every step is stored before the next: a stop, a refusal or a lost
// answer says something about that step only. What may have been posted is never
// posted again by itself.

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Sharer is a platform that files can be posted to.
type Sharer interface {
	// Takes says in words why a file cannot be posted there, as far as that is
	// known without asking; empty: it can.
	Takes(f files.File) string
	// Fit says how many of the files, from the first, go into one message, at
	// least one, and whether markdown goes into the same. If not, markdown is
	// sent first, with Send.
	Fit(to Destination, markdown string, list []files.File) (n int, with bool)
	// Share posts files that fit as one message, with markdown unless it is
	// empty, and returns an ID of the message if the platform says one. Its
	// errors are those of Send, and a PermanentError is in words for people.
	Share(ctx context.Context, to Destination, markdown string, list []Upload) (id string, err error)
}

// Uploader is a Sharer that takes the content of a file before it is posted.
// Nobody sees an upload, so doing it twice is harmless.
type Uploader interface {
	// Upload returns what Share needs in place of the content.
	Upload(ctx context.Context, f Upload) (id string, err error)
}

// Opener is a Sharer that says with Send where a direct message went, because
// files need that address.
type Opener interface {
	SendTo(ctx context.Context, to Destination, markdown string) (id, channel string, err error)
}

// Upload is a file to post.
type Upload struct {
	files.File
	// Uploaded is what Upload returned. Content is nil then.
	Uploaded string
	Content  io.ReadSeeker
	// Alone: it was refused in another form. Send it in the plainest one.
	Alone bool
}

const (
	// sharesAtOnce is how many releases with files are posted at the same time.
	// One that is stuck leaves room for others.
	sharesAtOnce = 3
	// maxShares is how often the content of a file is sent before it is given up.
	maxShares = 8
)

// whole is a content that knows whether all of it was read. What the platform
// did not get to the end, it did not post.
type whole struct {
	*os.File
	begun, ended atomic.Bool
}

func (w *whole) Read(p []byte) (int, error) {
	w.begun.Store(true)
	n, err := w.File.Read(p)
	if errors.Is(err, io.EOF) {
		w.ended.Store(true)
	}
	return n, err
}

// WriteTo hides the one of the file, which would pass Read by.
func (w *whole) WriteTo(out io.Writer) (int64, error) {
	return io.Copy(out, struct{ io.Reader }{w})
}

func (w *whole) Seek(offset int64, from int) (int64, error) {
	w.ended.Store(false)
	return w.File.Seek(offset, from)
}

// ShareAll posts releases with files until ctx ends.
func (s *Service) ShareAll(ctx context.Context) {
	ctx = store.System(ctx, "release")
	if err := s.st.Tx(ctx, "share.recover", func(tx *sqlitedb.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT dedupe_key FROM outgoing_messages WHERE state = 'sending' AND dedupe_key LIKE 'share:%'`)
		keys, err := store.Collect(rows, err, func(r *sql.Rows) (k string, err error) { err = r.Scan(&k); return k, err })
		for _, k := range keys {
			if err != nil {
				break
			}
			var goOn bool
			if goOn, err = s.board.Interrupted(ctx, tx, k); err == nil {
				_, err = tx.ExecContext(ctx, `UPDATE outgoing_messages SET state = CASE WHEN ? THEN 'pending' ELSE 'failed' END WHERE dedupe_key = ?`, goOn, k)
			}
		}
		return err
	}); err != nil && ctx.Err() == nil {
		s.log.Error("recover releases", "error", err)
	}
	busy, done := map[string]bool{}, make(chan string)
	for {
		due, next, err := s.dueShares(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("look for releases", "error", err)
		}
		for _, id := range due {
			if ctx.Err() != nil || busy[id] || len(busy) >= sharesAtOnce {
				continue
			}
			busy[id] = true
			go func() {
				if err := s.ShareNext(ctx, id); err != nil && ctx.Err() == nil {
					s.log.Error("post a release", "error", err)
					select {
					case <-ctx.Done():
					case <-time.After(time.Second):
					}
				}
				done <- id
			}()
		}
		if ctx.Err() != nil {
			for range busy {
				<-done
			}
			return
		}
		select {
		case <-ctx.Done():
		case id := <-done:
			delete(busy, id)
		case <-s.wakeShares:
		case <-time.After(next):
		}
	}
}

// dueShares returns the releases that are due, the oldest first, and how long
// until another one is.
func (s *Service) dueShares(ctx context.Context) (due []string, next time.Duration, err error) {
	next, now := idle, time.Now()
	rows, err := s.st.Read().QueryContext(ctx, `SELECT id, next_attempt_at FROM outgoing_messages WHERE state = 'pending' AND dedupe_key LIKE 'share:%' ORDER BY seq`)
	_, err = store.Collect(rows, err, func(r *sql.Rows) (struct{}, error) {
		var id string
		var at int64
		err := r.Scan(&id, &at)
		if wait := sqlitedb.FromMillis(at).Sub(now); wait > 0 {
			next = min(next, max(wait, 100*time.Millisecond))
		} else {
			due = append(due, id)
		}
		return struct{}{}, err
	})
	return due, next, err
}

// A step is one message, or one upload.
type step struct {
	id, key, platform string
	to                Destination
	body              string // empty: the text is there, or comes with no file
	text, upload      bool
	files             []board.SharedFile
	attempts          int
	created           time.Time
}

func (x step) ids() []string {
	out := []string{}
	for _, f := range x.files {
		out = append(out, f.ID)
	}
	return out
}

// ShareNext takes the next step of a release with files.
func (s *Service) ShareNext(ctx context.Context, id string) error {
	x, err := s.nextStep(ctx, id)
	if err != nil || x == nil {
		return err
	}
	external, channel, got, err := s.do(ctx, *x)
	// The result is kept even when the server is stopping.
	keep, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return s.stepped(keep, *x, external, channel, got, err, ctx.Err() != nil)
}

// nextStep finds out what is next, and stores that it is being done. Nothing is
// next when the release is at its end, which it stores too.
func (s *Service) nextStep(ctx context.Context, id string) (x *step, err error) {
	err = s.st.Tx(ctx, "share.next", func(tx *sqlitedb.Tx) error {
		x = nil
		n := step{id: id}
		var to string
		var created int64
		err := tx.QueryRowContext(ctx, `SELECT dedupe_key, platform, destination, body, attempts, created_at FROM outgoing_messages WHERE id = ? AND state = 'pending'`, id).
			Scan(&n.key, &n.platform, &to, &n.body, &n.attempts, &created)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err == nil {
			err = json.Unmarshal([]byte(to), &n.to)
		}
		if err != nil {
			return err
		}
		n.created = sqlitedb.FromMillis(created)
		// Asked before every step: it may have waited, and a reviewer allowed one
		// place, which must still be the one and still be allowed.
		stopped, err := s.board.MayPost(ctx, tx, n.key)
		if err != nil {
			return err
		}
		if stopped != "" {
			if err := s.board.NotShared(ctx, tx, n.key, board.NotPosted, stopped); err != nil {
				return err
			}
			return finish(ctx, tx, id, "dropped", stopped)
		}
		left, err := s.board.ToShare(ctx, tx, n.key)
		if err != nil {
			return err
		}
		p, _ := s.platforms[n.platform].(Sharer)
		open := []board.SharedFile{}
		for _, f := range left.Files {
			why := "SpaceMate cannot send files to " + cmp.Or(names[n.platform], n.platform) + "."
			if p != nil {
				why = p.Takes(f.File)
			}
			if why == "" {
				open = append(open, f)
			} else if err := s.board.Share(ctx, tx, n.key, []string{f.ID}, board.FileChange{State: board.Failed, Reason: why}); err != nil {
				return err
			}
		}
		if left.Said && len(open) == 0 {
			return s.allShared(ctx, tx, n)
		}
		plan(p, &n, left.Said, open)
		if _, err := tx.ExecContext(ctx, `UPDATE outgoing_messages SET state = ?, attempts = attempts + 1 WHERE id = ?`, map[bool]string{true: "pending", false: "sending"}[n.upload], id); err != nil {
			return err
		}
		if !n.upload && len(n.files) > 0 {
			for _, f := range n.files {
				if err := s.board.Share(ctx, tx, n.key, []string{f.ID}, board.FileChange{State: "sending", External: f.Uploaded}); err != nil {
					return err
				}
			}
		}
		x = &n
		return nil
	})
	return x, err
}

// plan chooses what the next step has. The text is never behind a file.
func plan(p Sharer, x *step, said bool, open []board.SharedFile) {
	together := []files.File{}
	for _, f := range open {
		if f.Alone {
			break
		}
		together = append(together, f.File)
	}
	if !said {
		x.text = true
		if len(together) == 0 {
			return
		}
		n, with := p.Fit(x.to, x.body, together)
		if with {
			x.files = open[:n]
		}
	} else {
		x.body = ""
		n := 1
		if len(together) > 0 {
			n, _ = p.Fit(x.to, "", together)
		}
		x.files = open[:n]
	}
	if _, ok := p.(Uploader); !ok {
		return
	}
	for _, f := range x.files {
		if f.Uploaded == "" {
			x.upload, x.text, x.files = true, false, []board.SharedFile{f}
			return
		}
	}
}

func finish(ctx context.Context, tx *sqlitedb.Tx, id, state, reason string) error {
	_, err := tx.ExecContext(ctx, `UPDATE outgoing_messages SET state = ?1, last_error = ?2, sent_at = CASE WHEN ?1 = 'sent' THEN ?3 END WHERE id = ?4`, state, reason, tx.NowMillis(), id)
	return err
}

// allShared ends a release whose text is there and whose files all went one way
// or another.
func (s *Service) allShared(ctx context.Context, tx *sqlitedb.Tx, x step) error {
	if err := s.board.Shared(ctx, tx, x.key); err != nil {
		return err
	}
	if err := finish(ctx, tx, x.id, "sent", ""); err != nil {
		return err
	}
	return s.sayMissing(ctx, tx, x.id)
}

// sayMissing tells the thread of a posting, whose text is there, how many files
// could not be posted, without their names. It says it once for a release.
func (s *Service) sayMissing(ctx context.Context, tx *sqlitedb.Tx, out string) error {
	var key, platform, conversation, task, to string
	if err := tx.QueryRowContext(ctx, `SELECT dedupe_key, platform, coalesce(conversation_id, ''), coalesce(task_id, ''), destination FROM outgoing_messages WHERE id = ?`, out).
		Scan(&key, &platform, &conversation, &task, &to); err != nil {
		return err
	}
	missing, err := s.board.Missing(ctx, tx, key)
	if err != nil || missing == 0 {
		return err
	}
	var said bool
	start, end := board.AboutMissing(key)
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM outgoing_messages WHERE dedupe_key LIKE ? || '%' || ?)`, start, end).Scan(&said); err != nil || said {
		return err
	}
	var dest Destination
	if err := json.Unmarshal([]byte(to), &dest); err != nil {
		return err
	}
	line := "A file could not be posted here. It is on the task page."
	if missing > 1 {
		line = fmt.Sprintf("%d files could not be posted here. They are on the task page.", missing)
	}
	return s.enqueue(ctx, tx, outgoing{Key: board.MissingKey(key), Platform: platform, Kind: "notice", Conversation: conversation, TaskID: task, To: dest, Body: line})
}

// got says what the platform read of the files of a step.
type got struct{ begun, ended bool }

// do does a step. channel is set when what follows has another address.
func (s *Service) do(ctx context.Context, x step) (external, channel string, g got, err error) {
	g.ended = true
	pf := s.platforms[x.platform]
	if pf == nil {
		return "", "", g, PermanentError{errors.New("the platform is not there")}
	}
	if len(x.files) == 0 {
		one, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if o, ok := pf.(Opener); ok {
			external, channel, err = o.SendTo(one, x.to, x.body)
			return external, channel, g, err
		}
		external, err = pf.Send(one, x.to, x.body)
		return external, "", g, err
	}
	p := pf.(Sharer) //nolint:forcetypeassert,errcheck // a step has files only for one
	var size int64
	for _, f := range x.files {
		size += f.Size
	}
	one, cancel := context.WithTimeout(ctx, files.TransferTime(size))
	defer cancel()
	list, contents := []Upload{}, []*whole{}
	defer func() {
		for _, c := range contents {
			g.begun = g.begun || c.begun.Load()
			g.ended = g.ended && c.ended.Load()
			_ = c.Close()
		}
	}()
	for _, f := range x.files {
		u := Upload{File: f.File, Uploaded: f.Uploaded, Alone: f.Alone}
		if u.Uploaded == "" {
			c, _, err := s.files.Open(one, f.ID, false)
			if err != nil {
				return "", "", g, RetryError{Err: err} // nothing was sent
			}
			w := &whole{File: c}
			contents, u.Content = append(contents, w), w
		}
		list = append(list, u)
	}
	if x.upload {
		external, err = p.(Uploader).Upload(one, list[0]) //nolint:forcetypeassert,errcheck // plan asked
		return external, "", g, err
	}
	body := ""
	if x.text {
		body = x.body
	}
	external, err = p.Share(one, x.to, body, list)
	return external, "", g, err
}

// stepped stores how a step went.
func (s *Service) stepped(ctx context.Context, x step, external, channel string, g got, err error, stopping bool) error {
	var permanent PermanentError
	var retry RetryError
	refused := errors.As(err, &permanent) && external == ""
	// An upload can be repeated, and so can what the platform did not get whole.
	again := err != nil && !refused && (x.upload || notSent(err, external) || external == "" && len(x.files) > 0 && !g.ended)
	if stopping && err != nil && !again && !refused {
		return nil // after the restart it is unclear
	}
	reason := ""
	if err != nil {
		reason = clean(err.Error(), 500)
		s.log.Warn("a step of a release failed", "platform", x.platform, "text", x.text, "files", len(x.files), "refused", refused, "again", again, "error", reason)
	}
	return s.st.Tx(ctx, "share.stepped", func(tx *sqlitedb.Tx) error {
		change := func(c board.FileChange) error { return s.board.Share(ctx, tx, x.key, x.ids(), c) }
		// next goes on after a while; fresh: something was achieved.
		next := func(wait time.Duration, fresh bool) error {
			_, err := tx.ExecContext(ctx, `UPDATE outgoing_messages SET state = 'pending', next_attempt_at = ?, last_error = ?, attempts = CASE WHEN ? THEN 0 ELSE attempts END WHERE id = ?`,
				tx.Now().Add(wait).UnixMilli(), reason, fresh, x.id)
			return err
		}
		stop := func(state, as string) error {
			if err := s.board.NotShared(ctx, tx, x.key, as, reason); err != nil {
				return err
			}
			if err := finish(ctx, tx, x.id, state, reason); err != nil || x.text {
				return err
			}
			return s.sayMissing(ctx, tx, x.id)
		}
		// apart makes what was refused or given up go by itself, each file in its
		// plainest form, before it counts as not posted.
		last := !x.text && len(x.files) == 1 && x.files[0].Alone
		apart := func(why string) error {
			if err := change(board.FileChange{State: map[bool]string{true: board.Failed, false: board.Waiting}[last], Reason: why, Alone: true}); err != nil {
				return err
			}
			return next(0, true)
		}
		switch {
		case err == nil && x.upload:
			if err := change(board.FileChange{State: board.Waiting, External: external}); err != nil {
				return err
			}
			return next(0, true)
		case err == nil:
			if x.text {
				if err := s.said(ctx, tx, x, external, channel); err != nil {
					return err
				}
			}
			for _, f := range x.files {
				if err := s.board.Share(ctx, tx, x.key, []string{f.ID}, board.FileChange{State: board.Posted, External: cmp.Or(f.Uploaded, external)}); err != nil {
					return err
				}
			}
			return next(0, true)
		case refused && len(x.files) > 0:
			return apart(reason)
		case refused:
			return stop("failed", board.Failed)
		case again:
			tried := g.begun
			for _, f := range x.files {
				if tried && f.Attempts+1 >= maxShares {
					return apart("It did not get through: " + reason)
				}
			}
			if time.Since(x.created) > sendFor {
				if err := change(board.FileChange{State: board.Waiting}); err != nil {
					return err
				}
				return stop("dropped", board.Failed)
			}
			for _, f := range x.files {
				if err := s.board.Share(ctx, tx, x.key, []string{f.ID}, board.FileChange{State: board.Waiting, Reason: reason, External: f.Uploaded, Tried: tried}); err != nil {
					return err
				}
			}
			if x.text {
				if err := s.board.Posted(ctx, tx, x.key, board.Waiting, reason); err != nil {
					return err
				}
			}
			wait := min(maxSendWait, time.Second<<min(x.attempts+1, 9))
			if errors.As(err, &retry) {
				wait = max(wait, retry.After)
			}
			return next(wait, false)
		}
		if err := change(board.FileChange{State: board.Unclear, Reason: reason}); err != nil {
			return err
		}
		if x.text {
			return stop("failed", board.Unclear)
		}
		return next(0, true)
	})
}

// said stores that the text of a release is there, and where the files go.
func (s *Service) said(ctx context.Context, tx *sqlitedb.Tx, x step, external, channel string) error {
	x.to.ChannelID = cmp.Or(channel, x.to.ChannelID)
	to, err := json.Marshal(x.to)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE outgoing_messages SET external_id = ?, destination = ? WHERE id = ?`, external, string(to), x.id); err != nil {
		return err
	}
	return s.board.Posted(ctx, tx, x.key, board.Posted, "")
}

// Takes says why files of a release cannot go where the task was asked for.
func (s *Service) Takes(ctx context.Context, q settings.Querier, t board.Task, list []files.File) ([]string, error) {
	out := make([]string, len(list))
	sp, err := s.spaces.Get(ctx, q, t.SpaceID)
	if err != nil {
		return nil, err
	}
	o, err := s.origin(ctx, q, t, sp)
	if err != nil || o.why != "" || o.in.Platform == Web {
		return out, err
	}
	p, ok := s.platforms[o.in.Platform].(Sharer)
	for i, f := range list {
		if !ok {
			out[i] = "SpaceMate cannot send files to " + names[o.in.Platform] + "."
		} else {
			out[i] = p.Takes(f)
		}
	}
	return out, nil
}
