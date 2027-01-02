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

// ShareScope is needed to post files. Without it everything else works.
const ShareScope = "files:write"

const mayNotShare = "SpaceMate may not send files in Slack. An administrator can add the permission " + ShareScope + " to the Slack app."

// Takes says why a file cannot be posted.
func (b *Bot) Takes(f files.File) string {
	if f.Size == 0 {
		return "It is empty, and Slack takes no empty file."
	}
	if c, err := b.current(); err == nil && slices.Contains(c.missing, ShareScope) {
		return mayNotShare
	}
	return ""
}

// Fit puts the text first. Slack does not say which message it made of a file,
// so a text that came with one could not be found again.
func (b *Bot) Fit(_ chat.Destination, _ string, list []files.File) (int, bool) {
	return min(len(list), 10), false
}

// Upload gives Slack the content. Nobody sees it, and Slack drops it if Share
// does not follow.
func (b *Bot) Upload(ctx context.Context, f chat.Upload) (string, error) {
	c, err := b.current()
	if err != nil {
		return "", chat.RetryError{Err: err}
	}
	to, err := c.api.GetUploadURLExternalContext(ctx, slack.GetUploadURLExternalParameters{FileName: f.Name, FileSize: int(f.Size)})
	if err != nil {
		return "", inWords(failure(chat.WithoutAddress(err)))
	}
	// The address is a secret for as long as it is valid.
	err = c.uploads.UploadToURL(ctx, slack.UploadToURLParameters{UploadURL: to.UploadURL, Reader: struct{ io.Reader }{f.Content}, Filename: f.Name})
	if err != nil {
		return "", inWords(failure(chat.WithoutAddress(err)))
	}
	return to.FileID, nil
}

// Share shows uploads in a thread, or in a direct message. Slack documents that
// this "can only be called once" and not what it answers to a second call, so
// the caller must not repeat one whose answer is not known.
func (b *Bot) Share(ctx context.Context, to chat.Destination, _ string, list []chat.Upload) (string, error) {
	c, err := b.current()
	if err != nil {
		return "", chat.RetryError{Err: err}
	}
	if to.Installation != c.team {
		return "", chat.PermanentError{Err: errors.New("the workspace is not the connected one")}
	}
	if !to.Private && to.ThreadID == "" {
		return "", chat.PermanentError{Err: errors.New("a channel message without a thread")}
	}
	p := slack.CompleteUploadExternalParameters{Channel: to.ChannelID, ThreadTimestamp: to.ThreadID}
	// A direct message that a command asked for is known by its person until
	// something is said there. channel_id takes no person, channels does.
	if to.Private && (strings.HasPrefix(to.ChannelID, "U") || strings.HasPrefix(to.ChannelID, "W")) {
		p.Channel, p.Channels = "", []string{to.ChannelID}
	}
	for _, f := range list {
		p.Files = append(p.Files, slack.FileSummary{ID: f.Uploaded, Title: f.Name})
	}
	_, err = c.api.CompleteUploadExternalContext(ctx, p)
	return "", inWords(failure(chat.WithoutAddress(err)))
}

// inWords says what a refusal of a file means for people.
func inWords(err error) error {
	var said slack.SlackErrorResponse
	var refused chat.PermanentError
	if !errors.As(err, &refused) || !errors.As(err, &said) {
		return err
	}
	why := "Slack did not take it: " + said.Err + "."
	switch said.Err {
	case "missing_scope", "not_allowed_token_type":
		why = mayNotShare
	case "blocked_file_type", "file_type_not_allowed", "file_uploads_except_images_disabled", "slack_connect_blocked_file_type":
		why = "This Slack workspace does not allow files of this type."
	case "file_uploads_disabled", "slack_connect_file_upload_sharing_blocked", "user_is_external_guest", "no_permission", "access_denied":
		why = "This Slack workspace or channel does not allow files from SpaceMate."
	case "file_upload_size_restricted":
		why = "It is larger than this Slack workspace allows."
	case "storage_limit_reached", "file_upload_quota_exceeded":
		why = "This Slack workspace has no room for more files."
	case "not_in_channel", "channel_not_found", "is_archived":
		why = "SpaceMate is not in this Slack channel any more, or it is archived."
	}
	return chat.PermanentError{Err: errors.New(why)}
}
