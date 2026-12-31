package claude

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/aurimasniekis/go-x/claude/dist"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/secret"
)

const (
	// keep is how many of the newest versions stay: the one in use and the
	// one before it.
	keep = 2
	// idleCheck is how often a Program that is not wanted asks again.
	idleCheck = 10 * time.Second
	// firstRetry doubles with every failure, up to lastRetry.
	firstRetry = 15 * time.Second
	lastRetry  = 10 * time.Minute

	downloading = "Claude Code, which I need to answer, is being downloaded. Please ask again in a few minutes."
	missing     = "I cannot answer yet: Claude Code could not be downloaded. An administrator finds the reason under Settings, Assistant."
)

// Program is Claude Code as SpaceMate downloads it: Anthropic's releases,
// checked and kept in a directory of their own. Nothing of the server waits
// for it but the requests that need it.
type Program struct {
	dir, target string
	log         *slog.Logger
	opts        []dist.Option

	mu      sync.Mutex
	manager *dist.Manager
	closed  bool
	current dist.Version // what requests run
	failed  error        // why the last update did not work
	logged  string       // the failure that is in the log already
}

// NewProgram keeps the releases that target names in dir: stable (also when it
// is empty), latest or an exact version. Nothing is touched before the first
// use, so this cannot fail. opts are for tests.
func NewProgram(dir, target string, log *slog.Logger, opts ...dist.Option) *Program {
	if target == "" {
		target = dist.ChannelStable
	}
	return &Program{dir: dir, target: target, log: log, opts: opts}
}

// open opens the directory, again each time until it can be used.
func (p *Program) open() (*dist.Manager, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.closed:
		return nil, errors.New("the server is stopping")
	case !dist.ValidTarget(p.target):
		return nil, fmt.Errorf("SPACEMATE_CLAUDE_VERSION is %q: it must be stable, latest or a version such as 2.1.351", p.target)
	case p.manager != nil:
		return p.manager, nil
	}
	dir, err := filepath.Abs(p.dir)
	if err != nil {
		return nil, err
	}
	m, err := dist.New(dir, append([]dist.Option{dist.WithKeep(keep)}, p.opts...)...)
	if err != nil {
		return nil, err
	}
	// What a download that was cut off left behind.
	if err := m.Clean(); err != nil {
		p.log.Warn("remove unfinished downloads of Claude Code", "error", err)
	}
	p.manager = m
	return m, nil
}

// Close stops downloads.
func (p *Program) Close() {
	p.mu.Lock()
	m := p.manager
	p.manager, p.closed = nil, true
	p.mu.Unlock()
	if m != nil {
		m.Close()
	}
}

// ready is the downloaded version a request can run now, or "".
func (p *Program) ready(m *dist.Manager) dist.Version {
	var have []dist.Version // newest first
	for _, i := range m.Installed() {
		have = append(have, i.Version)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case dist.ValidVersion(p.target):
		if slices.Contains(have, dist.Version(p.target)) {
			return dist.Version(p.target)
		}
	case slices.Contains(have, p.current):
		return p.current
	case len(have) > 0: // after a restart, before the first update
		return have[0]
	}
	return ""
}

// Acquire returns the program for one request. It stays until release is
// called, which is after its process has ended. A downloaded version is used
// at once, without asking the network; only without one does the call wait.
func (p *Program) Acquire(ctx context.Context) (path string, release func(), err error) {
	m, err := p.open()
	if err != nil {
		return "", nil, p.notReady(ctx, err)
	}
	v := p.ready(m)
	if v == "" {
		if v, err = m.Resolve(ctx, p.target); err != nil {
			return "", nil, p.notReady(ctx, err)
		}
	}
	res, release, err := m.Acquire(ctx, dist.Request{Target: string(v)})
	if err != nil {
		return "", nil, p.notReady(ctx, err)
	}
	return res.Path, release, nil
}

// Update downloads what target names now, lets requests run it and removes old
// versions.
func (p *Program) Update(ctx context.Context) error {
	err := p.update(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failed = err
	switch {
	case err == nil:
		if p.logged != "" {
			p.log.Info("Claude Code can be downloaded again")
		}
		p.logged = ""
	case p.logged != cause(err):
		// Once for each kind of failure, not at every retry.
		p.logged = cause(err)
		p.log.Warn("Claude Code could not be downloaded; trying again", "reason", p.logged, "error", secret.Cause(err))
	}
	return err
}

func (p *Program) update(ctx context.Context) error {
	m, err := p.open()
	if err != nil {
		return err
	}
	// Before the download too: the room may be needed.
	p.collect(ctx, m)
	v, err := m.Resolve(ctx, p.target)
	if err != nil {
		return err
	}
	if _, err := m.Ensure(ctx, v); err != nil {
		return err
	}
	p.mu.Lock()
	changed := p.current != v
	p.current = v
	p.mu.Unlock()
	if changed {
		p.log.Info("the assistant runs the downloaded Claude Code", "version", v)
	}
	p.collect(ctx, m)
	return nil
}

// collect removes old versions, but none that a request holds.
func (p *Program) collect(ctx context.Context, m *dist.Manager) {
	p.mu.Lock()
	pinned := []dist.Version{p.current}
	p.mu.Unlock()
	if dist.ValidVersion(p.target) {
		pinned = append(pinned, dist.Version(p.target))
	}
	removed, err := m.GC(ctx, pinned, nil)
	if err != nil && ctx.Err() == nil {
		p.log.Warn("remove old versions of Claude Code", "error", err)
	}
	for _, v := range removed {
		p.log.Info("removed an old version of Claude Code", "version", v)
	}
}

// Run keeps the program up to date while wanted says that it is needed, until
// ctx ends.
func (p *Program) Run(ctx context.Context, wanted func(context.Context) bool) {
	retry := firstRetry
	for ctx.Err() == nil {
		wait := idleCheck
		if wanted(ctx) {
			// A channel is looked at again after this; an exact version
			// that is there costs nothing to check.
			wait = dist.DefaultRefresh
			if err := p.Update(ctx); err != nil {
				wait, retry = retry, min(retry*2, lastRetry)
			} else {
				retry = firstRetry
			}
		}
		// In small steps, so that turning the assistant off and on again
		// does not wait for the next look.
		for on := wanted(ctx); wait > 0 && ctx.Err() == nil && wanted(ctx) == on; wait -= idleCheck {
			select {
			case <-ctx.Done():
			case <-time.After(min(wait, idleCheck)):
			}
		}
	}
}

// cause says in a few words why there is no program.
func cause(err error) string {
	var network *url.Error
	switch {
	case errors.Is(err, dist.ErrVerify):
		return "the download does not match its release manifest"
	case errors.Is(err, dist.ErrNotFound):
		return "Anthropic's release host has no such version for this system"
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "the disk of SPACEMATE_CLAUDE_DIR is full"
	case errors.Is(err, syscall.EROFS), errors.Is(err, fs.ErrPermission):
		return "SPACEMATE_CLAUDE_DIR cannot be written"
	case errors.As(err, &network):
		return "Anthropic's release host cannot be reached"
	}
	return "SPACEMATE_CLAUDE_DIR or the download is not usable"
}

// notReady explains a request that got no program.
func (p *Program) notReady(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	if ctx.Err() != nil {
		p.mu.Lock()
		failed := p.failed
		p.mu.Unlock()
		if failed == nil {
			return &chat.NotReady{Say: downloading, Err: fmt.Errorf("there is no Claude Code yet, it is still being downloaded: %s", secret.Cause(err))}
		}
		err = failed
	}
	// As text: a refused redirect names its target, signature and all, and this
	// is shown under Try it and stored with the request.
	return &chat.NotReady{Say: missing, Err: fmt.Errorf("there is no Claude Code yet, %s: %s", cause(err), secret.Cause(err))}
}
