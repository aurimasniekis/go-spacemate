package discord

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// reserve is how many of the sign-ins of a day are left alone. When all are
	// used, Discord resets the token of the bot.
	reserve = 50
	// quietFor is how long a connection may be lost before anybody hears of it.
	// Discord ends connections as a matter of routine.
	quietFor   = time.Minute
	handshake  = 15 * time.Second
	writeFor   = 10 * time.Second
	longest    = time.Minute // between two attempts
	maxPayload = 64 << 20
	// again is a code to close with that lets the session go on. 1000 and 1001
	// would end it.
	again = 4000
)

// Operations of the gateway.
const (
	opDispatch  = 0
	opHeartbeat = 1
	opIdentify  = 2
	opResume    = 6
	opReconnect = 7
	opInvalid   = 9
	opHello     = 10
	opAck       = 11
)

// Session is where the events stopped. Discord keeps it for some minutes after
// a connection ended, and sends what came in between.
type Session struct {
	ID, URL  string
	Sequence int64
}

// Event is something that happened, such as MESSAGE_CREATE.
type Event struct {
	Name string
	Data json.RawMessage
}

// Listener keeps a connection to the gateway.
type Listener struct {
	Client  *Client
	Intents int
	// Session goes on where it stopped; empty: a new one.
	Session Session
	// Handle takes an event. After an error the event counts as not received:
	// the connection is made anew, and Discord sends it again.
	Handle func(ctx context.Context, e Event) error
	// Moved hears of the session after every event that was handled.
	Moved func(s Session)
	// Up hears that the connection works. Down hears once when it has not for
	// Quiet, or a minute when that is 0.
	Up    func()
	Down  func(err error)
	Quiet time.Duration

	mu    sync.Mutex
	works bool
	last  error
	timer *time.Timer
}

// FinalError is a refusal that trying again does not change.
type FinalError struct {
	Code   int
	Reason string
}

func (e FinalError) Error() string {
	return fmt.Sprintf("discord ended the connection: %s (%d)", e.Reason, e.Code)
}

// TooManyStartsError says that nearly all new sessions of the day were used.
type TooManyStartsError struct{ Until time.Time }

func (e TooManyStartsError) Error() string {
	return "too many new connections to Discord in 24 hours; more could make Discord reset the token. It goes on at " + e.Until.UTC().Format("15:04 MST on 2 January")
}

// final are the close codes after which Discord wants no new attempt.
//
//nolint:gochecknoglobals // read-only
var final = map[int]string{
	4004: "the bot token is not valid", 4010: "invalid shard", 4011: "the bot is on too many servers for one connection", 4012: "invalid API version",
	4013: "invalid intents", 4014: "an intent is not allowed; turn on what is missing in Discord's developer portal",
}

// lost are the close codes after which the session cannot go on.
//
//nolint:gochecknoglobals // read-only
var lost = []int{websocket.CloseNormalClosure, websocket.CloseGoingAway, 4003, 4007, 4009}

var (
	errInvalid = errors.New("the session is not valid any more")
	errSilent  = errors.New("discord does not answer")
	errAsked   = errors.New("discord asked for a new connection")
)

// unreachableError says that the gateway could not be reached.
type unreachableError struct{ error }

func (e unreachableError) Unwrap() error { return e.error }

// patient is how many times in a row the address of a session may be
// unreachable. Then a new session gets a new address.
const patient = 4

// Run listens until ctx ends or an error is final: a FinalError, a
// TooManyStartsError or that the token is refused. Everything else it repairs
// itself.
func (l *Listener) Run(ctx context.Context) error {
	l.lose(errors.New("there was no connection yet"))
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.timer.Stop()
		l.works = true // a timer that fires now says nothing
	}()
	failed, unreachable := 0, 0
	for {
		began, moved := time.Now(), false
		err := l.once(ctx, func() { moved = true })
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var closed *websocket.CloseError
		var many TooManyStartsError
		switch {
		case errors.As(err, &many) || Status(err) == http.StatusUnauthorized:
			return err
		case errors.As(err, &closed):
			if why, ok := final[closed.Code]; ok {
				return FinalError{closed.Code, why}
			}
			if slices.Contains(lost, closed.Code) {
				l.Session = Session{}
			}
			err = fmt.Errorf("discord closed the connection (%d)", closed.Code) // the text is Discord's
		}
		var away unreachableError
		if unreachable++; !errors.As(err, &away) {
			unreachable = 0
		} else if unreachable >= patient {
			l.Session, unreachable = Session{}, 0
		}
		l.lose(err)
		if moved || time.Since(began) > time.Minute {
			failed = 0
		}
		wait := time.Duration(0) // a routine reconnect does not wait
		if failed > 0 {
			wait = min(time.Second<<min(failed-1, 10), longest)
			wait += rand.N(wait / 2) //nolint:gosec // only spreads the attempts
		}
		if l.Session.ID == "" {
			wait = max(wait, time.Second+rand.N(4*time.Second)) //nolint:gosec // Discord counts new sessions
		}
		failed++
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func (l *Listener) lose(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last = err
	if l.timer != nil && !l.works {
		return
	}
	l.works = false
	l.timer = time.AfterFunc(cmp.Or(l.Quiet, quietFor), func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !l.works {
			l.Down(l.last)
		}
	})
}

func (l *Listener) up() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.timer.Stop()
	l.works = true
	l.Up()
}

type payload struct {
	Op       int             `json:"op"`
	Data     json.RawMessage `json:"d"`
	Sequence *int64          `json:"s,omitempty"`
	Name     string          `json:"t,omitempty"`
}

// line is one connection.
type line struct {
	conn *websocket.Conn
	mu   sync.Mutex // gorilla allows one writer
	seq  atomic.Int64
	// waits is set while a heartbeat has no answer.
	waits atomic.Bool
}

func (c *line) send(op int, data any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.conn.SetWriteDeadline(time.Now().Add(writeFor)); err != nil {
		return err
	}
	return c.conn.WriteJSON(map[string]any{"op": op, "d": data})
}

func (c *line) beat() error {
	var seq any
	if n := c.seq.Load(); n > 0 {
		seq = n
	}
	return c.send(opHeartbeat, seq)
}

// close ends the connection so that the session can go on.
func (c *line) close() {
	_ = c.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(again, ""), time.Now().Add(time.Second))
	_ = c.conn.Close()
}

// once is one connection, from its start to its end.
func (l *Listener) once(ctx context.Context, moved func()) error {
	resume, address := l.Session.ID != "", l.Session.URL
	if !resume {
		g, err := l.Client.gateway(ctx)
		if err != nil {
			return err
		}
		if g.Starts.Remaining <= reserve {
			return TooManyStartsError{time.Now().Add(time.Duration(g.Starts.After) * time.Millisecond)}
		}
		address = g.URL
	}
	conn, err := l.Client.dial(ctx, address)
	if err != nil {
		if resume && errors.Is(err, errForeign) {
			l.Session = Session{}
		}
		return err
	}
	c := &line{conn: conn}
	c.seq.Store(l.Session.Sequence)
	ctx, cancel := context.WithCancelCause(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { <-ctx.Done(); c.close() })
	defer func() { cancel(nil); wg.Wait() }()

	if err := conn.SetReadDeadline(time.Now().Add(handshake)); err != nil {
		return err
	}
	var p payload
	var hello struct {
		Interval int64 `json:"heartbeat_interval"`
	}
	if err := conn.ReadJSON(&p); err != nil {
		return err
	}
	if p.Op != opHello || json.Unmarshal(p.Data, &hello) != nil || hello.Interval <= 0 {
		return errors.New("discord did not say hello")
	}
	wg.Go(func() {
		if err := c.beats(ctx, time.Duration(hello.Interval)*time.Millisecond); err != nil {
			cancel(err)
		}
	})
	if resume {
		err = c.send(opResume, map[string]any{"token": l.Client.token, "session_id": l.Session.ID, "seq": l.Session.Sequence})
	} else {
		err = c.send(opIdentify, map[string]any{"token": l.Client.token, "intents": l.Intents, "properties": map[string]string{"os": "linux", "browser": "bot", "device": "bot"}})
	}
	if err != nil {
		return err
	}
	for {
		p = payload{}
		if err := conn.ReadJSON(&p); err != nil {
			if why := context.Cause(ctx); why != nil {
				return why
			}
			return err
		}
		switch p.Op {
		case opHeartbeat:
			if err := c.beat(); err != nil {
				return err
			}
		case opAck:
			c.waits.Store(false)
		case opReconnect:
			return errAsked
		case opInvalid:
			if string(p.Data) != "true" {
				l.Session = Session{}
			}
			return errInvalid
		case opDispatch:
			if err := l.dispatch(ctx, c, p); err != nil {
				return err
			}
			if p.Name != "READY" && p.Name != "RESUMED" {
				moved()
			}
		}
	}
}

// dispatch hands an event on, and only then counts it as received.
func (l *Listener) dispatch(ctx context.Context, c *line, p payload) error {
	if p.Name == "READY" {
		var ready struct {
			ID  string `json:"session_id"`
			URL string `json:"resume_gateway_url"`
		}
		if err := json.Unmarshal(p.Data, &ready); err != nil {
			return errors.New("discord's READY cannot be read")
		}
		l.Session = Session{ID: ready.ID, URL: ready.URL}
	}
	if err := c.conn.SetReadDeadline(time.Time{}); err != nil { // the heartbeat watches from here on
		return err
	}
	if p.Name == "READY" || p.Name == "RESUMED" {
		l.up()
	}
	if err := l.Handle(ctx, Event{p.Name, p.Data}); err != nil {
		return err
	}
	if p.Sequence != nil {
		l.Session.Sequence = *p.Sequence
		c.seq.Store(*p.Sequence)
	}
	l.Moved(l.Session)
	return nil
}

// beats sends heartbeats until ctx ends. An error means that the connection is
// dead, although nobody closed it.
func (c *line) beats(ctx context.Context, every time.Duration) error {
	wait := time.Duration(rand.Float64() * float64(every)) //nolint:gosec // spreads the first ones, as Discord asks
	for {
		if sleep(ctx, wait) != nil {
			return nil //nolint:nilerr // that is the end it waits for
		}
		if c.waits.Swap(true) {
			return errSilent
		}
		if err := c.beat(); err != nil {
			return errSilent
		}
		wait = every
	}
}

var errForeign = errors.New("the address of the gateway is not one of Discord's")

// dial connects to the gateway. The token goes there, so the address, which
// comes from Discord or was stored, must be one of Discord's.
func (c *Client) dial(ctx context.Context, address string) (*websocket.Conn, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, errForeign
	}
	host := strings.ToLower(u.Hostname())
	ok := u.Scheme == "wss" && (host == "discord.gg" || strings.HasSuffix(host, ".discord.gg")) && (u.Port() == "" || u.Port() == "443")
	if base, err := url.Parse(c.base); err == nil && c.base != api { // a test
		ok = u.Host == base.Host
	}
	if !ok || u.User != nil {
		return nil, errForeign
	}
	u.RawQuery = "v=10&encoding=json"
	d := websocket.Dialer{HandshakeTimeout: handshake, Proxy: http.ProxyFromEnvironment}
	conn, res, err := d.DialContext(ctx, u.String(), http.Header{"User-Agent": {c.agent}})
	if res != nil && res.Body != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		return nil, unreachableError{fmt.Errorf("connect to Discord's gateway: %w", err)}
	}
	conn.SetReadLimit(maxPayload)
	return conn, nil
}
