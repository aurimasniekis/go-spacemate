package slackbot

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/slack-go/slack"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/files"
)

const (
	// FilesScope is needed to open files. Without it everything else works.
	FilesScope = "files:read"
	// fileHost is the only place files are fetched from.
	fileHost = "https://files.slack.com"
	// byID marks a file whose address Slack did not say, as in a channel shared
	// with another organization.
	byID = "id:"
)

// attached is what Slack says about the files of a message.
func attached(list []slack.File) []files.Announced {
	out := []files.Announced{}
	for _, f := range list {
		if f.Mode == "tombstone" { // deleted before anybody asked
			continue
		}
		a := files.Announced{ID: f.ID, Name: f.Name, Size: int64(f.Size), Ref: f.URLPrivateDownload}
		if a.Name == "" {
			a.Name = f.Title
		}
		if a.Ref == "" {
			a.Ref = f.URLPrivate
		}
		if a.Ref == "" {
			a.Ref = byID + f.ID
		}
		if external(f) {
			a.Reason = files.ReasonExternal
		}
		out = append(out, a)
	}
	return out
}

func external(f slack.File) bool { return f.IsExternal || f.Mode == "external" }

// Fetch writes a file of a message to w. The token goes to Slack's file host
// and nowhere else, whatever the address or a redirect says.
func (b *Bot) Fetch(ctx context.Context, ref string, w io.Writer) error {
	c, err := b.current()
	if err != nil {
		return err
	}
	if slices.Contains(c.missing, FilesScope) {
		return files.NotTaken{Reason: files.ReasonPermission}
	}
	if id, ok := strings.CutPrefix(ref, byID); ok {
		f, _, _, err := c.api.GetFileInfoContext(ctx, id, 1, 1)
		if err != nil {
			return refusal(err)
		}
		if external(*f) {
			return files.NotTaken{Reason: files.ReasonExternal}
		}
		if ref = f.URLPrivateDownload; ref == "" {
			ref = f.URLPrivate
		}
	}
	return c.files.Get(ctx, ref, w)
}

// refusal says whether an error of Slack's API is about this file for good.
func refusal(err error) error {
	var limit *slack.RateLimitedError
	if errors.As(err, &limit) {
		return chat.RetryError{Err: err, After: limit.RetryAfter}
	}
	var said slack.SlackErrorResponse
	if errors.As(err, &said) {
		switch said.Err {
		case "missing_scope", "not_allowed_token_type", "access_denied", "no_permission":
			return files.NotTaken{Reason: files.ReasonPermission, Err: err}
		case "file_not_found", "file_deleted":
			return files.NotTaken{Reason: files.ReasonGone, Err: err}
		}
	}
	return chat.WithoutAddress(err)
}
