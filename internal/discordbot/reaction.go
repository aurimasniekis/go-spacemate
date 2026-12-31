package discordbot

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

// Reacts reports whether the bot hears of reactions: on servers it does, and
// that needs no permission somebody would have to turn on.
func (b *Bot) Reacts(_ context.Context, to chat.Destination) bool {
	c, err := b.current()
	return err == nil && to.Installation == c.app && !to.Private
}

// Reaction is want: Discord lets people react with any emoji.
func (b *Bot) Reaction(want string) string { return want }

// waiting is the sign that a question waits for its answer.
const waiting = "⏳"

// SignAt is the message of the request. It may be in a thread, which its link
// says.
func (b *Bot) SignAt(in chat.Incoming) (chat.Posted, bool) {
	p := strings.Split(in.URL, "/")
	if len(p) < 2 {
		return chat.Posted{}, false
	}
	return chat.Posted{Platform: chat.Discord, Installation: in.Installation, ChannelID: p[len(p)-2], ID: in.Message.ID}, true
}

// Sign reacts to a message, or takes the reaction back. The first reaction of
// its kind needs the permission Add Reactions; without it nothing is shown.
func (b *Bot) Sign(ctx context.Context, on chat.Posted, put bool) error {
	c, err := b.current()
	if err != nil {
		return err
	}
	if on.Installation != c.app {
		return chat.PermanentError{Err: errors.New("the bot is not the connected one")}
	}
	react := c.api.Unreact
	if put {
		react = c.api.React
	}
	err = react(ctx, on.ChannelID, on.ID, waiting)
	if s := discord.Status(err); s >= http.StatusBadRequest && s < http.StatusInternalServerError && s != http.StatusTooManyRequests {
		return chat.PermanentError{Err: err}
	}
	return err
}

// reaction allows a question, if a member gave the emoji to the message that
// shows it. It asks Discord nothing, as taking events must not wait.
func (b *Bot) reaction(ctx context.Context, c *connected, r discord.Reaction) (took bool, err error) {
	if r.UserID == "" || r.UserID == c.bot || r.GuildID == "" || r.Emoji.ID != "" {
		return false, nil
	}
	// The event names the thread and not its channel. Discord's IDs are unique.
	on, want, ok, err := b.chat.Offered(ctx, chat.Discord, c.app, "", r.MessageID)
	if err != nil || !ok || !chat.SameEmoji(r.Emoji.Name, want) {
		return false, err
	}
	u := r.Member.User
	return b.chat.Approve(ctx, on, spaces.Person{Platform: chat.Discord, Installation: c.app, ExternalID: r.UserID, Name: u.Name(), Bot: u.Bot})
}
