package chat

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"
)

// States of a connection.
const (
	Off        = "off"
	Connecting = "connecting"
	Connected  = "connected"
	Failing    = "error"
)

// ConnectionStatus is how a chat platform is doing.
type ConnectionStatus struct {
	Platform     string    `json:"platform" enum:"slack,telegram,discord"`
	State        string    `json:"state" enum:"off,connecting,connected,error"`
	Name         string    `json:"name" doc:"The bot, and its workspace"`
	Installation string    `json:"installation" doc:"Workspace or bot ID, as channels name it"`
	Error        string    `json:"error"`
	Missing      []string  `json:"missing" doc:"Permissions the bot should have but does not"`
	Since        time.Time `json:"since"`
}

// ErrOff is what a connect function returns while the platform is turned off.
//
//nolint:gochecknoglobals // sentinel
var ErrOff = errors.New("turned off")

// Connection keeps a platform connected with the current settings.
type Connection struct {
	platform string
	log      *slog.Logger
	restart  chan struct{}
	// Changed hears when the connection breaks or works again; it may be nil.
	Changed func(ctx context.Context, platform string, ok bool, reason string)

	mu     sync.Mutex
	status ConnectionStatus
	broken bool
}

// NewConnection returns a connection that is off.
func NewConnection(platform string, log *slog.Logger) *Connection {
	return &Connection{platform: platform, log: log, restart: make(chan struct{}, 1), status: ConnectionStatus{Platform: platform, State: Off, Missing: []string{}, Since: time.Now()}}
}

// Reconfigured connects again with the settings as they are now.
func (c *Connection) Reconfigured() { kick(c.restart) }

// Status returns how it is doing.
func (c *Connection) Status() ConnectionStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Set changes the status.
func (c *Connection) Set(ctx context.Context, st ConnectionStatus) {
	c.mu.Lock()
	st.Platform, st.Error = c.platform, clean(st.Error, 500)
	if st.Missing == nil {
		st.Missing = []string{}
	}
	if st.Since = c.status.Since; st.State != c.status.State {
		st.Since = time.Now()
	}
	c.status = st
	var tell, ok bool
	switch {
	case st.State == Failing && !c.broken:
		c.broken, tell = true, true
	case st.State == Connected && c.broken:
		c.broken, tell, ok = false, true, true
	case st.State == Off:
		c.broken = false
	}
	c.mu.Unlock()
	if tell && c.Changed != nil {
		c.Changed(ctx, c.platform, ok, st.Error)
	}
}

// Run calls connect until ctx ends, and again after it failed or the settings
// changed. connect blocks while the connection works and calls Set once it
// does.
func (c *Connection) Run(ctx context.Context, connect func(context.Context) error) {
	wait := time.Second
	for ctx.Err() == nil {
		one, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		var err error
		began := time.Now()
		go func() { defer close(done); err = connect(one) }()
		changed := false
		select {
		case <-done:
			cancel()
		case <-c.restart:
			changed = true
			cancel()
			<-done
		case <-ctx.Done():
			cancel()
			<-done
		}
		switch {
		case ctx.Err() != nil:
			return
		case changed:
			wait = time.Second
			continue
		case errors.Is(err, ErrOff):
			c.Set(ctx, ConnectionStatus{State: Off})
			select {
			case <-ctx.Done():
			case <-c.restart:
			}
			continue
		}
		if err == nil {
			err = errors.New("the connection ended")
		}
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		st := c.Status()
		st.State, st.Error = Failing, err.Error()
		c.Set(ctx, st)
		c.log.Warn("a chat connection failed", "platform", c.platform, "error", clean(err.Error(), 500))
		select {
		case <-ctx.Done():
		case <-c.restart:
			wait = time.Second
		case <-time.After(wait + rand.N(wait/2)): //nolint:gosec // only spreads the retries
			wait = min(wait*2, 5*time.Minute)
		}
	}
}
