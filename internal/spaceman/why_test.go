package spaceman_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
)

func TestWhy(t *testing.T) {
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(untrusted.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	late, cancel := context.WithTimeout(t.Context(), -time.Second)
	t.Cleanup(cancel)

	ask := func(ctx context.Context, url string) string {
		_, err := spaceman.New(url, "spaceman_at_example-token").Spaces(ctx)
		return spaceman.Why(err)
	}
	for want, got := range map[string]string{
		"the certificate is not trusted": ask(t.Context(), untrusted.URL),
		"connection refused":             ask(t.Context(), closed.URL),
		"timed out":                      ask(late, closed.URL),
		"the name was not found":         spaceman.Why(&net.DNSError{Err: "no such host", IsNotFound: true}),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
