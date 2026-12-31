package app_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
)

// A check of SpaceMan that fails tells the person a reason and the log the
// cause, and neither has a token.
func TestSpaceManCheckLogsItsCause(t *testing.T) {
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(untrusted.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	const reading, inbox = "spaceman_at_reading-example", "spaceman_at_inbox-example"
	for _, c := range []struct{ name, url, why, cause string }{
		{"untrusted certificate", untrusted.URL, "the certificate is not trusted", "x509: "},
		{"refused connection", closed.URL, "connection refused", "connect: connection refused"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := apptest.New(t)
			admin := s.Admin()
			admin.Put(http.StatusOK, "/api/v1/settings/spaceman", map[string]any{"url": c.url, "read_token": reading, "inbox_token": inbox}, nil)

			var status struct {
				ReadError string `json:"read_error"`
			}
			admin.Want(http.StatusOK, "GET", "/api/v1/spaceman/status", nil, &status)
			if want := "SpaceMan could not be reached: " + c.why; status.ReadError != want {
				t.Errorf("the status says %q, want %q", status.ReadError, want)
			}
			s.Work()
			admin.Want(http.StatusAccepted, "POST", "/api/v1/jobs/spaceman-health/run", nil, nil)
			apptest.Eventually(t, "the health check to fail", func() bool { return strings.Contains(s.Logs(), "the health check failed") })

			logs := s.Logs()
			for _, want := range []string{"the check of the token for reading failed", "the health check failed", c.cause} {
				if !strings.Contains(logs, want) {
					t.Errorf("the log does not say %q:\n%s", want, logs)
				}
			}
			if strings.Contains(logs, reading) || strings.Contains(logs, inbox) {
				t.Errorf("a token is in the log:\n%s", logs)
			}
		})
	}
}
