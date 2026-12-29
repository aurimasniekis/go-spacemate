package secret_test

import (
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
)

func TestCause(t *testing.T) {
	err := fmt.Errorf("sign in: %w", &url.Error{Op: "Get", URL: "https://bot:hunter2@example.com/x?ticket=abc", Err: errors.New("spaceman_at_example-token refused")})
	want := "sign in: Get [address]: " + secret.Removed + " refused"
	if got := secret.Cause(err); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
