package discordbot

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
	"github.com/aurimasniekis/go-spacemate/internal/files"
)

// Discord's limits for what a bot sends. A server with boosts may allow larger
// files, but not a larger request.
const (
	maxFile    = 20 << 20
	maxRequest = 24 << 20 // Discord takes 25 MiB, with everything around the files
	maxFiles   = 10
)

// Takes says why a file cannot be posted.
func (b *Bot) Takes(f files.File) string {
	if f.Size > maxFile {
		return "It is larger than 20 MB, which is the most a Discord bot can send."
	}
	return ""
}

// Fit puts up to ten files into a message, with a text that fits into one.
func (b *Bot) Fit(_ chat.Destination, markdown string, list []files.File) (n int, with bool) {
	var size int64
	for _, f := range list {
		if n == maxFiles || n > 0 && size+f.Size > maxRequest {
			break
		}
		n, size = n+1, size+f.Size
	}
	return n, markdown != "" && len(split(format(markdown), partSize, maxParts)) == 1
}

// Share posts files as one message. Discord documents its protection against a
// second one for this call whatever it sends, so it holds for files too, for
// "a few minutes".
func (b *Bot) Share(ctx context.Context, to chat.Destination, markdown string, list []chat.Upload) (string, error) {
	c, err := b.current()
	if err != nil {
		return "", chat.RetryError{Err: err} // nothing was sent
	}
	if to.Installation != c.app {
		return "", chat.PermanentError{Err: errors.New("the bot is not the connected one")}
	}
	if !to.Private && to.ThreadID == "" {
		return "", chat.PermanentError{Err: errors.New("a channel message without a thread")}
	}
	p := discord.Post{Mentions: discord.Only(), Flags: discord.NoPreviews, Enforce: true}
	if markdown != "" {
		p.Content = split(format(markdown), partSize, maxParts)[0]
		if !to.Private {
			p.Content, p.Mentions = mention(to.MentionID, p.Content), discord.Only(to.MentionID)
		}
	}
	mark, with := []string{"files", p.Content}, []discord.File{}
	for _, f := range list {
		mark = append(mark, f.ID, f.SHA256)
		with = append(with, discord.File{Name: f.Name, Content: f.Content})
	}
	channel := to.ThreadID
	if to.Private {
		if channel, err = c.direct(ctx, to); err != nil {
			return "", failure(err)
		}
	}
	p.Nonce = nonce(append([]string{channel, to.ReplyTo}, mark...)...)
	m, err := c.api.PostFiles(ctx, channel, p, with)
	if !to.Private && discord.Is(err, discord.UnknownChannel) { // there is no thread yet, or not any more
		if err = c.startThread(ctx, to); err != nil {
			return "", failure(err)
		}
		m, err = c.api.PostFiles(ctx, channel, p, with)
	}
	return m.ID, inWords(failure(err))
}

// inWords says what a refusal of a file means for people.
func inWords(err error) error {
	var refused chat.PermanentError
	if !errors.As(err, &refused) {
		return err
	}
	why := "Discord did not take it: " + strings.TrimSuffix(err.Error(), ".") + "."
	switch {
	case discord.Is(err, discord.NoPermission, discord.MissingAccess):
		why = "The bot may not send files there. Somebody who manages the Discord server can give it the permission “Attach Files”."
	case discord.Is(err, discord.TooLarge, discord.FileTooLarge), discord.Status(err) == http.StatusRequestEntityTooLarge:
		why = "It is larger than this Discord server takes."
	case discord.Is(err, discord.NoUploads):
		why = "Discord has limited files on this server."
	}
	return chat.PermanentError{Err: errors.New(why)}
}
