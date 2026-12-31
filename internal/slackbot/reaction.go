package slackbot

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/slack-go/slack"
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

// waiting is Slack's name of the sign that a question waits for its answer.
const waiting = "hourglass_flowing_sand"

// SignAt is the message of the request.
func (b *Bot) SignAt(in chat.Incoming) (chat.Posted, bool) {
	return chat.Posted{Platform: chat.Slack, Installation: in.Installation, ChannelID: in.ChannelID, ID: in.Message.ID}, true
}

// Sign reacts to a message, or takes the reaction back. Without the permission
// to react nothing is shown.
func (b *Bot) Sign(ctx context.Context, on chat.Posted, put bool) error {
	c, err := b.current()
	if err != nil {
		return err
	}
	if on.Installation != c.team {
		return chat.PermanentError{Err: errors.New("the workspace is not the connected one")}
	}
	ref, react := slack.NewRefToMessage(on.ChannelID, on.ID), c.api.RemoveReactionContext
	if put {
		react = c.api.AddReactionContext
	}
	err = react(ctx, waiting, ref)
	var refused slack.SlackErrorResponse
	if errors.As(err, &refused) && (refused.Err == "already_reacted" || refused.Err == "no_reaction") {
		return nil
	}
	return failure(err)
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
