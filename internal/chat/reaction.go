package chat

import (
	"context"
	"database/sql"
	"strings"

	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Reactor is a platform that hears of reactions to the bot's messages and calls
// Approve. Without it only members of a space can ask it from there.
type Reactor interface {
	// Reacts reports whether a reaction to a message at to would be heard.
	Reacts(ctx context.Context, to Destination) bool
	// Reaction is the emoji that counts there when the settings want emoji,
	// which some platforms do not let people react with.
	Reaction(emoji string) string
}

// Offered finds the message on which a question waits to be allowed, and the
// emoji of the settings. An adapter asks this before anything else about a
// reaction, so it costs next to nothing and tells the platform nothing. An
// empty channel is for a platform whose message IDs are unique everywhere.
func (s *Service) Offered(ctx context.Context, platform, installation, channel, id string) (on Posted, emoji string, ok bool, err error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT approval_message FROM space_questions WHERE state = 'approval' AND state <> 'ended' AND approval_message <> ''`)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (key string, err error) { return key, r.Scan(&key) })
	if err != nil {
		return on, "", false, err
	}
	for _, key := range list {
		p := strings.SplitN(key, ":", 4)
		if len(p) != 4 || p[0] != platform || p[1] != installation || p[3] != id || channel != "" && p[2] != channel {
			continue
		}
		cfg, err := settings.Assistant.Get(ctx, s.st.Read())
		if err != nil || !*cfg.QuestionApproval {
			return on, "", false, err
		}
		return Posted{p[0], p[1], p[2], p[3]}, cfg.QuestionEmoji, true, nil
	}
	return on, "", false, nil
}

// SameEmoji reports whether two are the same emoji, also in another form: with
// or without the mark that asks for a picture, or in another skin tone.
func SameEmoji(a, b string) bool { return plainEmoji(a) == plainEmoji(b) }

func plainEmoji(e string) string {
	return strings.Map(func(r rune) rune {
		if r == 0xFE0E || r == 0xFE0F || r >= 0x1F3FB && r <= 0x1F3FF {
			return -1
		}
		return r
	}, e)
}
