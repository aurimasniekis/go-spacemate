package secret

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Cause is an error as the log may have it: without the address of the
// request, which may hold a password or a token, and without credentials.
func Cause(err error) string {
	text := err.Error()
	var at *url.Error
	if errors.As(err, &at) && at.URL != "" {
		text = strings.ReplaceAll(text, strconv.Quote(at.URL), "[address]")
	}
	return RemoveString(text)
}
