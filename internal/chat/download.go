package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/files"
)

// Downloads fetches files from the file host of a platform and from nowhere
// else, whatever an address or a redirect says. No error has an address in it:
// it may be a secret.
type Downloads struct {
	platform, host, token, refused string
	client                         *http.Client
}

var errElsewhere = errors.New("the address is not one of the platform's files")

// NewDownloads returns the downloads of a platform. host is the scheme and host
// of its files. token goes there with every request; it may be empty. refused is
// the reason when the platform does not let SpaceMate open a file.
func NewDownloads(platform, host, token, refused string) *Downloads {
	d := &Downloads{platform: platform, host: strings.ToLower(host), token: token, refused: refused}
	d.client = &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if !d.serves(r.URL) || len(via) > 3 {
			return errElsewhere
		}
		return nil
	}}
	return d
}

// serves reports whether u is on the file host.
func (d *Downloads) serves(u *url.URL) bool {
	return u.User == nil && u.Scheme+"://"+strings.ToLower(u.Host) == d.host
}

// Get writes the file at address to w.
func (d *Downloads) Get(ctx context.Context, address string, w io.Writer) error {
	u, err := url.Parse(address)
	if err != nil || !d.serves(u) {
		return files.NotTaken{Reason: files.ReasonExternal, Err: errElsewhere}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return files.NotTaken{Reason: files.ReasonFailed, Err: errElsewhere}
	}
	if d.token != "" {
		req.Header.Set("Authorization", "Bearer "+d.token)
	}
	res, err := d.client.Do(req)
	if errors.Is(err, errElsewhere) {
		// Slack sends whoever may not open a file to the sign-in page.
		return files.NotTaken{Reason: d.refused, Err: errors.New("the download was redirected away from the platform's files")}
	}
	if err != nil {
		return WithoutAddress(err)
	}
	defer func() { _ = res.Body.Close() }()
	said := fmt.Errorf("%s answered %d", d.platform, res.StatusCode)
	switch res.StatusCode {
	case http.StatusOK:
		_, err = io.Copy(w, res.Body)
		return WithoutAddress(err)
	case http.StatusUnauthorized, http.StatusForbidden:
		return files.NotTaken{Reason: d.refused, Err: said}
	case http.StatusNotFound, http.StatusGone:
		return files.NotTaken{Reason: files.ReasonGone, Err: said}
	}
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
		return RetryError{Err: said, After: time.Duration(s) * time.Second}
	}
	return said
}

// WithoutAddress is an error of a request without the address, which is not for
// the log.
func WithoutAddress(err error) error {
	var at *url.Error
	if errors.As(err, &at) {
		return at.Err
	}
	return err
}
