package chat

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

// The rule for a thread of a channel: while only one person writes in it, what
// they write is a request without a mention. Once another person has written,
// everybody needs a mention, for good. The platforms say what counts as a
// message of a person, and read the thread, outside their event handlers: see
// Lanes.

// ThreadRef names a thread of a channel.
type ThreadRef struct {
	Platform, Installation string
	// ChannelID may be empty where thread IDs are unique without it.
	ChannelID, ThreadID string
}

const (
	// readFor is how long reading a thread may take, and readPause how long a
	// thread is left alone after it could not be read.
	readFor   = 10 * time.Second
	readPause = time.Minute
	// waitFor is how old a message without a mention may get before its thread
	// is read.
	waitFor = 30 * time.Second
)

// Unread is a message without a mention, which is a request if reading its
// thread finds nobody but its author there.
type Unread struct {
	s                      *Service
	conversation, platform string
	channel                string
	since                  time.Time
}

// ReadThread reads a thread of a channel from after the message since, or all of
// it when since is empty. shared says that a person but the author wrote there.
// upTo is the newest message up to which everything was read, also when an error
// ends the reading; it is empty if that cannot be told.
type ReadThread func(ctx context.Context, channel, since string) (shared bool, upTo string, err error)

// FollowUp looks at a message that author wrote in a thread, with or without a
// mention. It asks no platform, so it may run in an event handler. It returns
// what still has to be read before a message without a mention is a request, and
// nil if it is none. read is false for a message that is never one by this rule,
// such as one with a mention: only who wrote it counts then.
//
// Nothing of the message is stored or logged here. Whoever may not use SpaceMate
// where the thread is gets nil, so that nothing of theirs is kept or counted.
func (s *Service) FollowUp(ctx context.Context, at ThreadRef, author string, read bool) (*Unread, error) {
	var id, channel string
	var shared bool
	var mine, theirs int
	// What only its person sees, such as the answer to a shortcut, is no part
	// in a thread.
	err := s.st.Read().QueryRowContext(ctx, `SELECT c.id, c.channel_id, c.shared,
		count(CASE WHEN json_extract(i.request, '$.message.author_id') = ?1 THEN 1 END), count(CASE WHEN json_extract(i.request, '$.message.author_id') <> ?1 THEN 1 END)
		FROM conversations c JOIN invocations i ON i.conversation_id = c.id AND coalesce(json_extract(i.request, '$.to.ephemeral'), 0) = 0
		WHERE c.platform = ?2 AND c.installation = ?3 AND c.thread_id = ?4 AND (?5 = '' OR c.channel_id = ?5) AND c.private = 0 GROUP BY c.id`,
		author, at.Platform, at.Installation, at.ThreadID, at.ChannelID).Scan(&id, &channel, &shared, &mine, &theirs)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	case shared:
		return nil, nil
	case theirs > 0:
		return nil, s.share(ctx, id)
	case !read || mine == 0 || s.paused(id):
		return nil, nil
	}
	if ok, err := s.mayFollow(ctx, at, channel, author); err != nil || !ok {
		return nil, err
	}
	return &Unread{s: s, conversation: id, platform: at.Platform, channel: channel, since: time.Now()}, nil
}

// mayFollow reports whether author may use SpaceMate in a channel, by the check
// every request gets. Whether they are of another organization is what their
// last request said.
func (s *Service) mayFollow(ctx context.Context, at ThreadRef, channel, author string) (bool, error) {
	who := spaces.Person{Platform: at.Platform, Installation: at.Installation, ExternalID: author}
	identity, err := s.known(ctx, s.st.Read(), who)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	who.Foreign = identity.Foreign
	p, _, err := s.find(ctx, invocation{in: Incoming{Platform: at.Platform, Installation: at.Installation, ChannelID: channel, Person: who}})
	return p.ok, err
}

// Request reads what is new in the thread and reports whether message is a
// request. A thread that cannot be read is left alone for a while, and its
// messages need a mention.
func (u *Unread) Request(ctx context.Context, message string, read ReadThread) bool {
	s := u.s
	if ctx.Err() != nil || s.paused(u.conversation) {
		return false
	}
	if time.Since(u.since) > s.WaitFor {
		s.log.Warn("a message without a mention is left alone, because it waited too long for its thread to be read", "platform", u.platform)
		return false
	}
	shared, checked, err := s.readState(ctx, u.conversation)
	if err != nil || shared {
		u.failed(ctx, err)
		return false
	}
	if !later(message, checked) {
		return true // read with an earlier message
	}
	one, cancel := context.WithTimeout(ctx, s.ReadFor)
	defer cancel()
	more, upTo, err := read(one, u.channel, checked)
	if more {
		u.failed(ctx, s.share(ctx, u.conversation))
		return false
	}
	if upTo != "" && later(upTo, checked) {
		u.failed(ctx, s.st.Tx(ctx, "chat.checked", func(tx *sqlitedb.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE conversations SET checked = ? WHERE id = ?`, upTo, u.conversation)
			return err
		}))
	}
	if err != nil {
		if ctx.Err() == nil {
			s.pause(u.conversation)
			s.log.Warn("a message without a mention is left alone, because its thread could not be read", "platform", u.platform, "error", secret.Cause(err))
		}
		return false
	}
	// Somebody else may have written while it was read.
	shared, _, err = s.readState(ctx, u.conversation)
	u.failed(ctx, err)
	return err == nil && !shared
}

func (u *Unread) failed(ctx context.Context, err error) {
	if err != nil && ctx.Err() == nil {
		u.s.log.Error("check a thread", "platform", u.platform, "error", err)
	}
}

// readState is what is known of a conversation's thread: whether more than one
// person has written in it, and up to which message it was read.
func (s *Service) readState(ctx context.Context, conversation string) (shared bool, checked string, err error) {
	err = s.st.Read().QueryRowContext(ctx, `SELECT shared, checked FROM conversations WHERE id = ?`, conversation).Scan(&shared, &checked)
	return shared, checked, err
}

// later reports whether message a came after b. IDs of messages are numbers, or
// times of the same width, so the longer one is later.
func later(a, b string) bool { return len(a) > len(b) || len(a) == len(b) && a > b }

func (s *Service) paused(conversation string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.pauses[conversation])
}

func (s *Service) pause(conversation string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(s.pauses, func(_ string, end time.Time) bool { return now.After(end) })
	s.pauses[conversation] = now.Add(s.ReadPause)
}

// share notes that more than one person has written in a conversation's thread.
func (s *Service) share(ctx context.Context, conversation string) error {
	return s.st.Tx(ctx, "chat.shared", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE conversations SET shared = 1 WHERE id = ?`, conversation)
		return err
	})
}
