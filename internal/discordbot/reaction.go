package discordbot

import (
	"context"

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
