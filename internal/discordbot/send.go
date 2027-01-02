package discordbot

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
)

const (
	maxParts = 8
	partSize = 1900 // Discord takes 2,000, and the mention comes on top
	// valid is how long an interaction can be answered, with some time to spare.
	valid = 14 * time.Minute
	// young is how long a refusal may only mean that Discord has not heard yet
	// that the command arrived: the answer can be faster than that.
	young = time.Minute
)

// Send posts Markdown, in as many messages as it needs. In a channel it goes
// into the thread, which it starts if need be, and begins with a mention of the
// person it is for. Nobody else is notified, whatever the text says.
func (b *Bot) Send(ctx context.Context, to chat.Destination, markdown string) (string, error) {
	c, err := b.current()
	if err != nil {
		return "", chat.RetryError{Err: err} // nothing was sent
	}
	if to.Installation != c.app {
		return "", chat.PermanentError{Err: errors.New("the bot is not the connected one")}
	}
	parts := split(format(markdown), partSize, maxParts)
	if to.Interaction != "" {
		if done, err := c.respond(ctx, to.Interaction, parts); done {
			return "", err
		}
		// Discord does not take the answer any more: say it in a direct message.
		to.Private, to.ChannelID = true, to.MentionID
	}
	if to.Private {
		channel, err := c.direct(ctx, to)
		if err != nil {
			return "", failure(err)
		}
		return c.post(ctx, to, channel, parts)
	}
	if to.ThreadID == "" {
		return "", chat.PermanentError{Err: errors.New("a channel message without a thread")}
	}
	parts[0] = mention(to.MentionID, parts[0])
	id, err := c.post(ctx, to, to.ThreadID, parts)
	if id == "" && discord.Is(err, discord.UnknownChannel) { // there is no thread yet, or not any more
		if refused := c.startThread(ctx, to); refused != nil {
			return "", c.explain(ctx, to, failure(refused), "Create Public Threads")
		}
		id, err = c.post(ctx, to, to.ThreadID, parts)
	}
	return id, c.explain(ctx, to, err, "Send Messages in Threads")
}

// direct returns the channel of a direct message.
func (c *connected) direct(ctx context.Context, to chat.Destination) (string, error) {
	if to.ChannelID != to.MentionID {
		return to.ChannelID, nil
	}
	ch, err := c.api.Direct(ctx, to.MentionID) // a person and not yet a conversation
	return ch.ID, err
}

// startThread starts the thread a message belongs into, unless it is there.
func (c *connected) startThread(ctx context.Context, to chat.Destination) error {
	name := cmp.Or(to.Title, untitled)
	err := c.api.StartThread(ctx, to.ChannelID, to.ThreadID, name)
	// The name is made of what somebody wrote, and Discord may not take it.
	if name != untitled && discord.Status(err) == http.StatusBadRequest && !discord.Is(err, discord.ThreadExists) {
		err = c.api.StartThread(ctx, to.ChannelID, to.ThreadID, untitled)
	}
	if discord.Is(err, discord.ThreadExists) {
		return nil
	}
	return err
}

// post sends the parts and returns the ID of the first. Each has a mark that
// makes Discord drop it if it is sent again soon after.
func (c *connected) post(ctx context.Context, to chat.Destination, channel string, parts []string) (first string, err error) {
	whom := discord.Only()
	if !to.Private {
		whom = discord.Only(to.MentionID)
	}
	for i, part := range parts {
		m, err := c.api.Post(ctx, channel, discord.Post{Content: part, Mentions: whom, Flags: discord.NoPreviews, Nonce: nonce(channel, to.ReplyTo, strconv.Itoa(i), part), Enforce: true})
		if err != nil {
			return first, failure(err)
		}
		if i == 0 {
			first = m.ID
		}
	}
	return first, nil
}

func nonce(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil)[:12]) // Discord takes 25 characters
}

// explain tells people why there is no answer, when the bot may not write one
// where it belongs. The answer itself stays out of the open channel.
func (c *connected) explain(ctx context.Context, to chat.Destination, err error, permission string) error {
	var why string
	switch {
	case discord.Is(err, discord.NoPermission, discord.MissingAccess):
		why = "I cannot answer here: I lack the permission “" + permission + "”. Somebody who manages this server can give it to me."
	case discord.Is(err, discord.TooManyThreads):
		why = "I cannot answer here: this server has too many active threads."
	case discord.Is(err, discord.WrongChannel):
		why = "I cannot answer here: this channel has no threads. Please ask in another one."
	default:
		return err
	}
	// Without the message there is nobody to tell.
	_, _ = c.api.Post(ctx, to.ChannelID, discord.Post{Content: why, Mentions: discord.Only(), Flags: discord.NoPreviews, Nonce: nonce(to.ThreadID, why), Enforce: true,
		Reply: &discord.ReplyTo{MessageID: to.ThreadID, MustExist: true}})
	return chat.PermanentError{Err: err}
}

// respond shows the answer to a command. done is false when it has to go
// elsewhere.
func (c *connected) respond(ctx context.Context, interaction string, parts []string) (done bool, err error) {
	id, token, _ := strings.Cut(interaction, "/")
	age := time.Since(discord.Time(id))
	if age > valid {
		return false, nil
	}
	p := discord.Post{Content: parts[0], Mentions: discord.Only(), Flags: discord.NoPreviews}
	if err := c.api.Answer(ctx, c.app, token, p); err != nil {
		switch discord.Status(err) {
		case http.StatusNotFound:
			if age < young {
				return true, chat.RetryError{Err: err, After: time.Second}
			}
			return false, nil
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusBadRequest:
			return false, nil
		}
		return true, failure(err)
	}
	for _, part := range parts[1:] {
		p.Content, p.Flags = part, discord.NoPreviews|discord.Ephemeral
		if err := c.api.Follow(ctx, c.app, token, p); err != nil {
			return true, failure(err)
		}
	}
	return true, nil
}

// failure says whether trying again can help.
func failure(err error) error {
	var said *discord.Error
	if err == nil || !errors.As(err, &said) {
		return err
	}
	switch {
	case said.Status == http.StatusTooManyRequests:
		return chat.RetryError{Err: err, After: said.After}
	case said.Status == http.StatusUnauthorized: // until there is another token
		return chat.RetryError{Err: err}
	case said.Status >= 400 && said.Status < 500 && said.Status != http.StatusRequestTimeout:
		return chat.PermanentError{Err: err}
	}
	return err
}
