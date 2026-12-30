package spaceman

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// The cases where nothing was sent, besides a refused connection.
func TestNothingSent(t *testing.T) {
	var reached bool
	untrusted := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	t.Cleanup(untrusted.Close)

	refusing := func(status int) string {
		p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		t.Cleanup(p.Close)
		return p.URL
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()

	// The environment's proxy is read once for a process, and never used for a
	// local address: so the client gets one of its own.
	through := func(proxy string) *Client {
		u, err := url.Parse(proxy)
		if err != nil {
			t.Fatal(err)
		}
		tr := newTransport()
		tr.Proxy = http.ProxyURL(u)
		t.Cleanup(tr.CloseIdleConnections)
		c := New("https://spaceman.example.com", "spaceman_at_example-token")
		c.http.Transport = tr
		return c
	}
	cases := map[string]struct {
		client *Client
		why    string
	}{
		"a refused certificate": {New(untrusted.URL, "spaceman_at_example-token"), "the certificate is not trusted"},
		"a dead proxy":          {through(dead.URL), "connection refused"},
	}
	for _, status := range []int{403, 407, 502} {
		cases["a proxy that answers "+strconv.Itoa(status)] = struct {
			client *Client
			why    string
		}{through(refusing(status)), "the proxy refused the connection with status " + strconv.Itoa(status)}
	}
	for name, tc := range cases {
		_, err := tc.client.Spaces(t.Context())
		if !NotSent(err) {
			t.Errorf("%s may have been received: %v", name, err)
		}
		if why := Why(err); why != tc.why || strings.Contains(why, "127.0.0.1") {
			t.Errorf("%s: %q, want %q", name, why, tc.why)
		}
	}
	if reached {
		t.Error("a request reached the server with the untrusted certificate")
	}
}

// A question that arrived never looks like one that was not sent, also when the
// connection was used before and nothing listens any more after it broke. Go
// would send it again by itself and report only that this did not connect.
func TestAskIsSentOnce(t *testing.T) {
	var asked atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Method == http.MethodPost && asked.Add(1) == 2 {
			_ = srv.Listener.Close()
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id": "inq_1", "state": "queued", "items": []}`))
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "spaceman_at_example-token")
	// Leaves a connection behind that could be used again.
	if _, err := c.Spaces(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Ask(t.Context(), "spc_1", "one", NewInquiry{Question: "Why?"}); err != nil {
		t.Fatal(err)
	}
	_, err := c.Ask(t.Context(), "spc_1", "two", NewInquiry{Question: "Why?"})
	if err == nil || NotSent(err) || asked.Load() != 2 {
		t.Errorf("sent %d times, and it says that nothing was sent: %v (%v)", asked.Load()-1, NotSent(err), err)
	}
}
