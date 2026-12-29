package slackbot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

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

var errElsewhere = errors.New("the address is not one of Slack's files")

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
	u, err := url.Parse(ref)
	if err != nil || !c.serves(u) {
		return files.NotTaken{Reason: files.ReasonExternal, Err: errElsewhere}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return files.NotTaken{Reason: files.ReasonFailed, Err: errElsewhere}
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.download.Do(req)
	if errors.Is(err, errElsewhere) {
		// Slack sends whoever may not open a file to the sign-in page.
		return files.NotTaken{Reason: files.ReasonPermission, Err: errors.New("the download was redirected away from Slack's files")}
	}
	if err != nil {
		return plain(err)
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return files.NotTaken{Reason: files.ReasonPermission, Err: fmt.Errorf("slack answered %d", res.StatusCode)}
	case http.StatusNotFound, http.StatusGone:
		return files.NotTaken{Reason: files.ReasonGone, Err: fmt.Errorf("slack answered %d", res.StatusCode)}
	default:
		err := fmt.Errorf("slack answered %d", res.StatusCode)
		if s, serr := strconv.Atoi(res.Header.Get("Retry-After")); serr == nil && s > 0 {
			return chat.RetryError{Err: err, After: time.Duration(s) * time.Second}
		}
		return err
	}
	_, err = io.Copy(w, res.Body)
	return plain(err)
}

// serves reports whether u is on the file host.
func (c *connected) serves(u *url.URL) bool {
	return u.User == nil && u.Scheme+"://"+strings.ToLower(u.Host) == c.files
}

// downloads returns the client for files, which follows a redirect only on the
// file host.
func (c *connected) downloads() *http.Client {
	return &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if !c.serves(r.URL) || len(via) > 3 {
			return errElsewhere
		}
		return nil
	}}
}

// plain is an error of a download without the address, which is not for the log.
func plain(err error) error {
	var at *url.Error
	if errors.As(err, &at) {
		return at.Err
	}
	return err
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
	return plain(err)
}
