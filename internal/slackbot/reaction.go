package slackbot

import (
	"context"
	"slices"
	"strings"

	"github.com/slack-go/slack/slackevents"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

// ReactionsScope is needed to hear of reactions. Without it everything else
// works, and only members of a space can ask it.
const ReactionsScope = "reactions:read"

// approves is the emoji used when Slack's name for the one in the settings is
// not known here.
const approves = "✅"

// emoji are the reactions that can allow a question, by the names Slack has for
// them. Slack's events say the name and not the emoji.
//
//nolint:gochecknoglobals // read-only
var emoji = map[string]string{
	"white_check_mark": approves, "heavy_check_mark": "✔️", "ballot_box_with_check": "☑️",
	"+1": "👍", "thumbsup": "👍", "ok": "🆗", "ok_hand": "👌", "100": "💯",
	"clap": "👏", "raised_hands": "🙌", "handshake": "🤝", "pray": "🙏", "saluting_face": "🫡", "writing_hand": "✍️",
	"rocket": "🚀", "eyes": "👀", "tada": "🎉", "heart": "❤️", "fire": "🔥", "star": "⭐",
	"large_green_circle": "🟢", "heavy_plus_sign": "➕", "bell": "🔔", "question": "❓", "incoming_envelope": "📨",
}

// Reacts reports whether the bot hears of reactions. Slack does not say whether
// the app subscribes to the event, only what it may do.
func (b *Bot) Reacts(_ context.Context, to chat.Destination) bool {
	c, err := b.current()
	return err == nil && to.Installation == c.team && !slices.Contains(c.missing, ReactionsScope)
}

// Reaction is want, if Slack's name for it is known.
func (b *Bot) Reaction(want string) string {
	for _, e := range emoji {
		if chat.SameEmoji(e, want) {
			return want
		}
	}
	return approves
}

// reaction allows a question, if a member gave the emoji to the message that
// shows it. Everything else is left alone without a word.
func (b *Bot) reaction(ctx context.Context, c *connected, e *slackevents.ReactionAddedEvent) error {
	if e.User == "" || e.User == c.user || e.Item.Type != "message" {
		return nil
	}
	on, want, ok, err := b.chat.Offered(ctx, chat.Slack, c.team, e.Item.Channel, e.Item.Timestamp)
	if err != nil || !ok {
		return err
	}
	name, _, _ := strings.Cut(e.Reaction, "::") // the skin tone
	if !chat.SameEmoji(emoji[name], b.Reaction(want)) {
		return nil
	}
	p := b.person(ctx, c, e.User, "")
	_, err = b.chat.Approve(ctx, on, spaces.Person{Platform: chat.Slack, Installation: c.team, ExternalID: e.User, Name: p.name, Foreign: p.foreign, Bot: p.bot})
	return err
}
