package claude_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/claude/dist"
	"github.com/aurimasniekis/go-x/claude/dist/disttest"
	"github.com/aurimasniekis/go-x/claude/headless/headlesstest"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/claude"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
)

const (
	up      = iota // the release host answers
	refused        // every request fails at once
	silent         // requests hang, as behind a firewall that drops them
)

// host is a fake release host whose releases run the fake claude, and which
// can be cut off.
type host struct {
	*disttest.Server
	t     *testing.T
	fake  *headlesstest.Fake
	net   atomic.Int32
	dir   string
	log   buffer
	trans http.RoundTripper
}

type buffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func (h *host) RoundTrip(r *http.Request) (*http.Response, error) {
	switch h.net.Load() {
	case refused:
		return nil, errors.New("connection refused")
	case silent:
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	return h.trans.RoundTrip(r)
}

func newHost(t *testing.T) *host {
	t.Helper()
	fake, err := headlesstest.New(headlesstest.Script{headlesstest.Serve()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fake.Close() })
	h := &host{Server: disttest.New(t), t: t, fake: fake, dir: filepath.Join(t.TempDir(), "claude")}
	h.trans = h.Client().Transport
	t.Cleanup(func() { disttest.MakeWritable(h.dir) })
	return h
}

func (h *host) script(version string) []byte {
	return []byte("#!/bin/sh\n# " + version + "\nexec '" + h.fake.Path() + "' \"$@\"\n")
}

// release publishes version and points stable at it.
func (h *host) release(version string) {
	h.Add(version, h.script(version))
	h.SetPointer("stable", version)
}

func (h *host) program(target string) *claude.Program {
	p := claude.NewProgram(h.dir, target, slog.New(slog.NewTextHandler(&h.log, nil)),
		dist.WithBaseURL(h.BaseURL()), dist.WithPlatform(disttest.Platform), dist.WithHTTPClient(&http.Client{Transport: h}),
		// Every look asks the host.
		dist.WithRefresh(time.Nanosecond))
	h.t.Cleanup(p.Close)
	return p
}

func (h *host) versions() []string {
	out := []string{}
	entries, err := os.ReadDir(h.dir)
	if err != nil && !os.IsNotExist(err) {
		h.t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() && dist.ValidVersion(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

func ask(ctx context.Context, p *claude.Program) (chat.Answer, error) {
	return claude.Runtime{Program: p}.Ask(ctx, settings.AssistantValues{Auth: settings.ClaudeHost, MaxTurns: 3}, chat.Job{Prompt: "hello"})
}

// held returns the version of the program a request would run, and holds it.
func held(t *testing.T, p *claude.Program) (string, func()) {
	t.Helper()
	path, release, err := p.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Base(filepath.Dir(path)), release
}

func notReady(t *testing.T, err error, say, why string) {
	t.Helper()
	var not *chat.NotReady
	if !errors.As(err, &not) {
		t.Fatalf("not a reason to wait: %v", err)
	}
	if !strings.Contains(not.Say, say) || !strings.Contains(err.Error(), why) {
		t.Errorf("said %q, because %v; want %q and %q", not.Say, err, say, why)
	}
}

func TestDownloadAndUse(t *testing.T) {
	h := newHost(t)
	h.release("2.1.100")
	p := h.program("")
	for range 2 {
		if a, err := ask(t.Context(), p); err != nil || a.Text != "echo: hello" {
			t.Fatalf("%+v: %v", a, err)
		}
	}
	if n := h.BinaryHits.Load(); n != 1 {
		t.Errorf("%d downloads", n)
	}
	calls, err := h.fake.Calls()
	if err != nil || len(calls) != 2 {
		t.Fatalf("%d calls: %v", len(calls), err)
	}
	if v, _ := calls[0].Getenv("DISABLE_AUTOUPDATER"); v != "1" {
		t.Errorf("it may update itself: %q", v)
	}

	// The program under Settings goes first.
	other, err := headlesstest.New(headlesstest.Script{headlesstest.Serve()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	cfg := settings.AssistantValues{Auth: settings.ClaudeHost, MaxTurns: 3, Binary: other.Path()}
	if _, err := (claude.Runtime{Program: p}).Ask(t.Context(), cfg, chat.Job{Prompt: "x"}); err != nil {
		t.Fatal(err)
	}
	if calls, err := other.Calls(); err != nil || len(calls) != 1 {
		t.Errorf("the program of the settings: %d calls, %v", len(calls), err)
	}
}

func TestWrongChecksum(t *testing.T) {
	h := newHost(t)
	h.release("2.1.100")
	h.SetBinary("2.1.100", h.script("tampered"))
	p := h.program("stable")
	_, err := ask(t.Context(), p)
	notReady(t, err, "could not be downloaded", "does not match its release manifest")
	if err := p.Update(t.Context()); !errors.Is(err, dist.ErrVerify) {
		t.Errorf("update: %v", err)
	}
	if v := h.versions(); len(v) != 0 {
		t.Errorf("kept %v", v)
	}
	// It tries again by itself.
	h.release("2.1.100")
	if err := p.Update(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := ask(t.Context(), p); err != nil {
		t.Fatal(err)
	}
}

func TestNoNetwork(t *testing.T) {
	h := newHost(t)
	h.release("2.1.100")
	h.net.Store(refused)
	p := h.program("stable")
	for range 3 {
		if err := p.Update(t.Context()); err == nil {
			t.Fatal("updated without a network")
		}
	}
	_, err := ask(t.Context(), p)
	notReady(t, err, "could not be downloaded", "release host cannot be reached")
	if n := strings.Count(h.log.String(), "could not be downloaded"); n != 1 {
		t.Errorf("logged %d times: %s", n, h.log.String())
	}

	h.net.Store(up)
	if err := p.Update(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Later there is no network: what is there runs, and no request waits for
	// the host to answer, also after a restart.
	h.net.Store(silent)
	p.Close()
	p = h.program("stable")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if _, err := ask(ctx, p); err != nil || ctx.Err() != nil {
		t.Fatalf("with the host silent: %v", err)
	}
	h.net.Store(refused)
	if err := p.Update(t.Context()); err != nil {
		t.Logf("update offline: %v", err)
	}
	if _, err := ask(t.Context(), p); err != nil {
		t.Fatalf("without a network: %v", err)
	}
}

func TestUpdateWhileARequestRuns(t *testing.T) {
	h := newHost(t)
	h.release("2.1.100")
	p := h.program("stable")
	if err := p.Update(t.Context()); err != nil {
		t.Fatal(err)
	}
	version, release := held(t, p)

	// A download that does not end delays nothing.
	h.release("2.1.101")
	h.Hold("2.1.101")
	done := make(chan error)
	go func() { done <- p.Update(t.Context()) }()
	for h.BinaryHits.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	during, over := held(t, p)
	over()
	if version != "2.1.100" || during != "2.1.100" {
		t.Errorf("ran %s and %s", version, during)
	}
	h.Release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"2.1.102", "2.1.103"} {
		h.release(v)
		if err := p.Update(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	// Held: it stays. The others that are old are gone.
	if got := h.versions(); !slices.Equal(got, []string{"2.1.100", "2.1.102", "2.1.103"}) {
		t.Errorf("while it runs: %v", got)
	}
	release()
	if now, over := held(t, p); now != "2.1.103" {
		t.Errorf("ran %s", now)
	} else {
		over()
	}
	// A request lets go when its process has ended.
	if _, err := ask(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"2.1.104", "2.1.105"} {
		h.release(v)
		if err := p.Update(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.versions(); !slices.Equal(got, []string{"2.1.104", "2.1.105"}) {
		t.Errorf("old versions stayed: %v", got)
	}
}

func TestTwoRequestsWithNothingThere(t *testing.T) {
	h := newHost(t)
	h.release("2.1.100")
	h.Hold()
	p := h.program("stable")
	done := make(chan error)
	for range 2 {
		go func() { _, err := ask(t.Context(), p); done <- err }()
	}
	for h.BinaryHits.Load() < 1 {
		time.Sleep(time.Millisecond)
	}
	// One that does not have the time says what it waited for.
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, err := ask(ctx, p)
	notReady(t, err, "is being downloaded", "still being downloaded")
	h.Release()
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if n := h.BinaryHits.Load(); n != 1 {
		t.Errorf("%d downloads", n)
	}
}

func TestExactVersion(t *testing.T) {
	h := newHost(t)
	h.release("2.1.101")
	h.Add("2.1.100", h.script("2.1.100"))
	p := h.program("2.1.100")
	if err := p.Update(t.Context()); err != nil {
		t.Fatal(err)
	}
	version, release := held(t, p)
	release()
	if version != "2.1.100" {
		t.Errorf("ran %s", version)
	}
	// Another version that is downloaded is not the one asked for.
	_, err := ask(t.Context(), h.program("9.9.9"))
	notReady(t, err, "could not be downloaded", "no such version")
}

func TestUnusable(t *testing.T) {
	h := newHost(t)
	h.release("2.1.100")
	_, err := ask(t.Context(), h.program("newest"))
	notReady(t, err, "could not be downloaded", "SPACEMATE_CLAUDE_VERSION")

	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.dir = file
	_, err = ask(t.Context(), h.program("stable"))
	notReady(t, err, "could not be downloaded", "not usable")

	if os.Geteuid() == 0 {
		return // root writes everywhere
	}
	h.dir = t.TempDir()
	if err := os.Chmod(h.dir, 0o500); err != nil { //nolint:gosec // a directory needs x
		t.Fatal(err)
	}
	_, err = ask(t.Context(), h.program("stable"))
	notReady(t, err, "could not be downloaded", "cannot be written")
}

// A release host that sends elsewhere is refused, and the signed address it
// names is shown nowhere.
func TestRefusedRedirect(t *testing.T) {
	away := httptest.NewTLSServer(http.RedirectHandler("https://storage.example.com/claude?X-Goog-Signature=SIGNEDSECRET", http.StatusFound))
	defer away.Close()
	var log buffer
	p := claude.NewProgram(filepath.Join(t.TempDir(), "claude"), "stable", slog.New(slog.NewTextHandler(&log, nil)),
		dist.WithBaseURL(away.URL), dist.WithPlatform(disttest.Platform), dist.WithHTTPClient(away.Client()))
	defer p.Close()
	if err := p.Update(t.Context()); err == nil {
		t.Fatal("followed to another host")
	}
	_, err := ask(t.Context(), p)
	notReady(t, err, "could not be downloaded", "refusing a redirect to another host")
	for where, text := range map[string]string{"log": log.String(), "error": err.Error()} {
		if strings.Contains(text, "SIGNEDSECRET") || strings.Contains(text, "storage.example.com") {
			t.Errorf("the address is in the %s: %s", where, text)
		}
	}
}

// The program only looks for releases while it is wanted.
func TestRun(t *testing.T) {
	h := newHost(t)
	h.release("2.1.100")
	p := h.program("stable")
	ctx, cancel := context.WithCancel(t.Context())
	var asked atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx, func(context.Context) bool { asked.Add(1); return false })
	}()
	for asked.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if len(h.versions()) != 0 || h.BinaryHits.Load() != 0 {
		t.Error("downloaded for nobody")
	}

	ctx, cancel = context.WithCancel(t.Context())
	done = make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx, func(context.Context) bool { return true })
	}()
	for len(h.versions()) == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}
