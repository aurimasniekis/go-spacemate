package telegrambot

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/aurimasniekis/go-x/telegram/bot"
	"github.com/aurimasniekis/go-x/telegram/markdown"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/files"
)

// Telegram's limits for what a bot uploads.
const (
	maxFile    = 50 << 20
	maxPhoto   = 10 << 20
	maxSides   = 10_000 // width and height of a photo together
	maxRatio   = 20
	maxCaption = 1024
	maxAlbum   = 10
)

// Takes says why a file cannot be posted.
func (b *Bot) Takes(f files.File) string {
	switch {
	case f.Size == 0:
		return "It is empty, and Telegram takes no empty file."
	case f.Size > maxFile:
		return "It is larger than 50 MB, which is the most a Telegram bot can send."
	}
	return ""
}

// photo reports whether Telegram shows a file as a photo. Everything else is a
// document.
func photo(f files.File) bool {
	w, h := f.Width, f.Height
	return f.Kind == files.Image && slices.Contains([]string{"image/jpeg", "image/png", "image/webp"}, f.MediaType) &&
		f.Size <= maxPhoto && w > 0 && h > 0 && w+h <= maxSides && max(w, h) <= maxRatio*min(w, h)
}

// Fit puts up to ten photos, or ten documents, into an album; Telegram does not
// mix them. A text is their caption if it is short enough.
func (b *Bot) Fit(to chat.Destination, text string, list []files.File) (n int, with bool) {
	var size int64
	for _, f := range list {
		if n == maxAlbum || n > 0 && (photo(f) != photo(list[0]) || size+f.Size > maxFile) {
			break
		}
		n, size = n+1, size+f.Size
	}
	if text != "" {
		_, _, with = caption(to, text)
	}
	return n, with
}

// caption is a text below a file; ok is false when it is too long for that.
func caption(to chat.Destination, text string) (out string, entities []bot.MessageEntity, ok bool) {
	if text == "" {
		return "", nil, true
	}
	msg := markdown.Parse(text).Render(markdown.Options{MaxParts: maxParts, Limit: markdown.MessageLimit - 200})
	if len(msg.Parts) != 1 {
		return "", nil, false
	}
	p := &bot.SendMessageParams{Text: msg.Parts[0].Text, Entities: msg.Parts[0].Entities}
	mention(p, to)
	return p.Text, p.Entities, markdown.UTF16Len(p.Text) <= maxCaption
}

// Share posts files as one message or one album.
func (b *Bot) Share(ctx context.Context, to chat.Destination, text string, list []chat.Upload) (string, error) {
	api, channel, err := b.at(to)
	if err != nil {
		return "", err
	}
	topic, _ := strconv.ParseInt(to.TopicID, 10, 64)
	words, entities, _ := caption(to, text)
	var sent bot.Message
	file := func(i int) bot.InputFile { return bot.UploadFile(list[i].Name, list[i].Content) }
	// Refused as a photo, it may still go as a document.
	shown := photo(list[0].File) && !list[0].Alone
	switch {
	case len(list) > 1:
		p := &bot.SendMediaGroupParams{ChatID: channel, MessageThreadID: topic}
		for i := range list {
			m := bot.InputMedia{Type: bot.InputMediaDocument, Media: file(i)}
			if shown {
				m.Type = bot.InputMediaPhoto
			}
			p.Media = append(p.Media, m)
		}
		// Below an album of photos the caption of the first is shown; each
		// document has its own, and the last is next to what follows.
		at := 0
		if !shown {
			at = len(list) - 1
		}
		p.Media[at].Caption, p.Media[at].CaptionEntities = words, entities
		var all []bot.Message
		if all, err = api.SendMediaGroup(ctx, p); len(all) > 0 {
			sent = all[0]
		}
	case shown:
		sent, err = api.SendPhoto(ctx, &bot.SendPhotoParams{ChatID: channel, MessageThreadID: topic, Photo: file(0), Caption: words, CaptionEntities: entities})
	default:
		sent, err = api.SendDocument(ctx, &bot.SendDocumentParams{ChatID: channel, MessageThreadID: topic, Document: file(0), Caption: words, CaptionEntities: entities})
	}
	if err != nil {
		return "", inWords(failure(err))
	}
	return strconv.FormatInt(sent.MessageID, 10), nil
}

// inWords says what a refusal of a file means for people.
func inWords(err error) error {
	var refused chat.PermanentError
	var said *bot.Error
	if !errors.As(err, &refused) || !errors.As(err, &said) {
		return err
	}
	why := "Telegram did not take it: " + said.Description + "."
	switch said.Code {
	case http.StatusRequestEntityTooLarge:
		why = "It is larger than Telegram takes."
	case http.StatusForbidden:
		why = "Telegram does not let the bot write or send files there: " + said.Description + "."
	}
	return chat.PermanentError{Err: errors.New(why)}
}
