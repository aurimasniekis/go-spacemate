package chat

import (
	"context"
	"database/sql"
	"errors"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
)

// The rule for a thread of a channel: while only one person writes in it, what
// they write is a request without a mention. Once another person has written,
// everybody needs a mention, for good. The platforms say what counts as a
// message of a person, and read the thread.

// ThreadRef names a thread of a channel.
type ThreadRef struct {
	Platform, Installation string
	// ChannelID may be empty where thread IDs are unique without it.
	ChannelID, ThreadID string
}

// FollowUp reports whether a message without a mention, which author wrote in a
// thread, is a request. others reads the thread of the channel and reports
// whether anybody but the author wrote there; an error says that it cannot be
// known. It is nil for a message that is never a request, such as one that
// mentions somebody else: only who wrote it counts then.
//
// Nothing of the message is stored or logged here. The platform is asked only
// about a thread in which SpaceMate takes part and that has one person so far.
func (s *Service) FollowUp(ctx context.Context, at ThreadRef, author string, others func(ctx context.Context, channel string) (bool, error)) (bool, error) {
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
		return false, nil
	case err != nil:
		return false, err
	case shared:
		return false, nil
	case theirs > 0:
		return false, s.share(ctx, id)
	case others == nil || mine == 0:
		return false, nil
	}
	more, err := others(ctx, channel)
	if err != nil {
		s.log.Warn("a message without a mention is left alone, because its thread could not be read", "platform", at.Platform, "error", secret.Cause(err))
		return false, nil
	}
	if more {
		return false, s.share(ctx, id)
	}
	return true, nil
}

// share notes that more than one person has written in a conversation's thread.
func (s *Service) share(ctx context.Context, conversation string) error {
	return s.st.Tx(ctx, "chat.shared", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE conversations SET shared = 1 WHERE id = ?`, conversation)
		return err
	})
}
