package telegrambot

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/aurimasniekis/go-x/telegram/bot"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/files"
)

// attached is the file of a message. Telegram allows one.
func attached(m *bot.Message) []files.Announced {
	var id, unique, name string
	var size int64
	switch {
	case m.Document != nil: // an animation comes as a document too
		id, unique, name, size = m.Document.FileID, m.Document.FileUniqueID, m.Document.FileName, m.Document.FileSize
	case len(m.Photo) > 0:
		// The same photo in several sizes.
		p := m.Photo[0]
		for _, x := range m.Photo {
			if x.Width*x.Height > p.Width*p.Height {
				p = x
			}
		}
		id, unique, name, size = p.FileID, p.FileUniqueID, "photo.jpg", p.FileSize
	case m.Voice != nil:
		id, unique, name, size = m.Voice.FileID, m.Voice.FileUniqueID, "voice.ogg", m.Voice.FileSize
	case m.Audio != nil:
		id, unique, name, size = m.Audio.FileID, m.Audio.FileUniqueID, m.Audio.FileName, m.Audio.FileSize
	case m.Video != nil:
		id, unique, name, size = m.Video.FileID, m.Video.FileUniqueID, m.Video.FileName, m.Video.FileSize
	case m.VideoNote != nil:
		id, unique, name, size = m.VideoNote.FileID, m.VideoNote.FileUniqueID, "video.mp4", m.VideoNote.FileSize
	default:
		return nil
	}
	if name == "" {
		if name = "file"; m.Audio != nil {
			name = "audio"
		} else if m.Video != nil {
			name = "video.mp4"
		}
	}
	a := files.Announced{ID: strconv.FormatInt(m.MessageID, 10) + ":" + unique, Ref: id, Name: name, Size: size}
	if size > bot.MaxDownloadSize {
		a.Reason = files.ReasonPlatform
	}
	return []files.Announced{a}
}

// Fetch writes a file of a message to w.
func (b *Bot) Fetch(ctx context.Context, ref string, w io.Writer) error {
	api, _, err := b.current()
	if err != nil {
		return err
	}
	f, err := api.GetFile(ctx, ref)
	if err == nil {
		_, err = api.Download(ctx, f, w)
	}
	var said *bot.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, bot.ErrTooLarge) || errors.As(err, &said) && strings.Contains(said.Description, "too big"):
		return files.NotTaken{Reason: files.ReasonPlatform, Err: err}
	case errors.As(err, &said) && (said.Code == 400 || said.Code == 404):
		return files.NotTaken{Reason: files.ReasonGone, Err: err}
	}
	if wait, ok := bot.RetryAfter(err); ok {
		return chat.RetryError{Err: err, After: wait}
	}
	return err
}
