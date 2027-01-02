// Package discord is a small client for a Discord bot: the calls of the REST API
// a bot needs to talk in channels, threads and direct messages, and the gateway
// that brings it the events. It is not a complete one.
//
// Two things are why it exists. An event counts as received only after it was
// handled, so what could not be stored comes again. And no error and no log has
// an address, a token or what somebody wrote in it.
package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	api = "https://discord.com/api/v10"
	// patience is the longest time a call waits when Discord asks to.
	patience   = 5 * time.Second
	maxAnswer  = 32 << 20
	maxRetries = 5
)

// Client calls the REST API with the token of a bot.
type Client struct {
	token, base, agent string
	http               *http.Client
	// slow is for uploads, which may take longer and have a deadline each.
	slow *http.Client
}

// New returns a client. agent names the program, as Discord asks every bot to:
// "DiscordBot (address, version)". base replaces the address of the API, for
// tests; empty: the real one.
func New(token, base, agent string) *Client {
	if base == "" {
		base = api
	}
	// The API does not redirect, and the token must not follow.
	stay := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{token: token, base: strings.TrimRight(base, "/"), agent: agent, http: &http.Client{Timeout: 30 * time.Second, CheckRedirect: stay}, slow: &http.Client{CheckRedirect: stay}}
}

// Codes of errors that say more than the status.
const (
	UnknownChannel  = 10003
	UnknownMessage  = 10008
	TooLarge        = 40005
	MissingAccess   = 50001
	CannotMessage   = 50007
	NoPermission    = 50013
	WrongChannel    = 50024
	FileTooLarge    = 50045
	ThreadExists    = 160004
	TooManyThreads  = 160006
	NoUploads       = 400001
	unknownInternal = 0
)

// Error is a refusal of the API.
type Error struct {
	Status  int
	Code    int
	Message string
	// After is how long Discord asks to wait; 0: it did not.
	After time.Duration
}

func (e *Error) Error() string {
	if e.Code == unknownInternal {
		return fmt.Sprintf("discord answered %d", e.Status)
	}
	return fmt.Sprintf("discord answered %d: %s (%d)", e.Status, e.Message, e.Code)
}

// Is reports whether err is a refusal with one of the codes.
func Is(err error, codes ...int) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	for _, c := range codes {
		if e.Code == c {
			return true
		}
	}
	return false
}

// Status is the HTTP status of a refusal, and 0 for another error.
func Status(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// do sends a request. When Discord asks to wait and that is short, it waits.
func (c *Client) do(ctx context.Context, method, path string, authorized bool, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	return patiently(ctx, func() error { return c.once(ctx, method, path, authorized, body, out) })
}

// patiently repeats a call that Discord refused because it was too early.
func patiently(ctx context.Context, call func() error) error {
	for try := 1; ; try++ {
		err := call()
		var e *Error
		if !errors.As(err, &e) || e.Status != http.StatusTooManyRequests || e.After > patience || try >= maxRetries {
			return err
		}
		if end, ok := ctx.Deadline(); ok && time.Until(end) < e.After+time.Second {
			return err
		}
		if err := sleep(ctx, e.After); err != nil {
			return err
		}
	}
}

func (c *Client) once(ctx context.Context, method, path string, authorized bool, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return errors.New("the request to Discord is malformed") // the error has the address
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if authorized {
		req.Header.Set("Authorization", "Bot "+c.token)
	}
	return c.send(c.http, req, out)
}

func (c *Client) send(with *http.Client, req *http.Request, out any) error {
	req.Header.Set("User-Agent", c.agent)
	res, err := with.Do(req)
	if err != nil {
		var at *url.Error
		if errors.As(err, &at) {
			err = at.Err // without the address, which may have a token in it
		}
		return fmt.Errorf("ask Discord: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("read Discord's answer: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return refusal(res, b)
	}
	if out == nil || len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("Discord's answer is not what its documentation says") //nolint:staticcheck // a name
	}
	return nil
}

func refusal(res *http.Response, b []byte) error {
	var said struct {
		Code    int     `json:"code"`
		Message string  `json:"message"`
		After   float64 `json:"retry_after"`
	}
	_ = json.Unmarshal(b, &said) // a proxy in between may answer something else
	e := &Error{Status: res.StatusCode, Code: said.Code, Message: said.Message}
	if after, err := strconv.ParseFloat(res.Header.Get("Retry-After"), 64); err == nil {
		said.After = max(said.After, after)
	}
	if said.After > 0 {
		e.After = time.Duration(math.Ceil(said.After*1000)) * time.Millisecond
	} else if res.StatusCode == http.StatusTooManyRequests {
		e.After = time.Second
	}
	return e
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// Application returns the application the token belongs to.
func (c *Client) Application(ctx context.Context) (a Application, err error) {
	return a, c.do(ctx, http.MethodGet, "/applications/@me", true, nil, &a)
}

// Me returns the bot's own user.
func (c *Client) Me(ctx context.Context) (u User, err error) {
	return u, c.do(ctx, http.MethodGet, "/users/@me", true, nil, &u)
}

// SetCommands replaces all commands of the application.
func (c *Client) SetCommands(ctx context.Context, application string, list []Command) error {
	return c.do(ctx, http.MethodPut, "/applications/"+url.PathEscape(application)+"/commands", true, list, nil)
}

// Channel returns a channel, thread or direct message.
func (c *Client) Channel(ctx context.Context, id string) (ch Channel, err error) {
	return ch, c.do(ctx, http.MethodGet, "/channels/"+url.PathEscape(id), true, nil, &ch)
}

// Guild returns a server.
func (c *Client) Guild(ctx context.Context, id string) (g Guild, err error) {
	return g, c.do(ctx, http.MethodGet, "/guilds/"+url.PathEscape(id), true, nil, &g)
}

// PageSize is the most messages Messages returns.
const PageSize = 100

// Messages returns the messages of a channel or thread before the ID, or the
// last ones when it is empty, the newest first.
func (c *Client) Messages(ctx context.Context, channel, before string, limit int) (list []Message, err error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if before != "" { // Discord takes no empty ID
		q.Set("before", before)
	}
	return list, c.do(ctx, http.MethodGet, "/channels/"+url.PathEscape(channel)+"/messages?"+q.Encode(), true, nil, &list)
}

// Message returns one message.
func (c *Client) Message(ctx context.Context, channel, id string) (m Message, err error) {
	return m, c.do(ctx, http.MethodGet, "/channels/"+url.PathEscape(channel)+"/messages/"+url.PathEscape(id), true, nil, &m)
}

// Post sends a message to a channel, thread or direct message.
func (c *Client) Post(ctx context.Context, channel string, p Post) (m Message, err error) {
	return m, c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(channel)+"/messages", true, p, &m)
}

// PostFiles is Post with files. It reads each from its start.
func (c *Client) PostFiles(ctx context.Context, channel string, p Post, list []File) (m Message, err error) {
	p.Attachments = []NewAttachment{}
	for i, f := range list {
		p.Attachments = append(p.Attachments, NewAttachment{ID: i, Name: f.Name})
	}
	said, err := json.Marshal(p)
	if err != nil {
		return m, err
	}
	return m, patiently(ctx, func() error {
		for _, f := range list {
			if _, err := f.Content.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}
		body, in := io.Pipe()
		form := multipart.NewWriter(in)
		written := make(chan struct{})
		go func() {
			defer close(written)
			_ = in.CloseWithError(writeFiles(form, said, list))
		}()
		// The files are the caller's again only when nothing reads them any more.
		defer func() { _ = body.Close(); <-written }()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/channels/"+url.PathEscape(channel)+"/messages", body)
		if err != nil {
			return errors.New("the request to Discord is malformed") // the error has the address
		}
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "Bot "+c.token)
		return c.send(c.slow, req, &m)
	})
}

func writeFiles(form *multipart.Writer, said []byte, list []File) error {
	part, err := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="payload_json"`}, "Content-Type": {"application/json"}})
	if err == nil {
		_, err = part.Write(said)
	}
	for i, f := range list {
		if err != nil {
			return err
		}
		if part, err = form.CreateFormFile("files["+strconv.Itoa(i)+"]", f.Name); err == nil {
			_, err = io.Copy(part, struct{ io.Reader }{f.Content})
		}
	}
	return errors.Join(err, form.Close())
}

// StartThread starts a thread from a message. The thread has the ID of the
// message.
func (c *Client) StartThread(ctx context.Context, channel, message, name string) error {
	return c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(channel)+"/messages/"+url.PathEscape(message)+"/threads", true, map[string]string{"name": name}, nil)
}

// Direct opens the direct messages with a user.
func (c *Client) Direct(ctx context.Context, user string) (ch Channel, err error) {
	return ch, c.do(ctx, http.MethodPost, "/users/@me/channels", true, map[string]string{"recipient_id": user}, &ch)
}

// Typing shows for some seconds that the bot is writing.
func (c *Client) Typing(ctx context.Context, channel string) error {
	return c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(channel)+"/typing", true, nil, nil)
}

// React puts the bot's own emoji on a message, and Unreact takes it away.
func (c *Client) React(ctx context.Context, channel, message, emoji string) error {
	return c.do(ctx, http.MethodPut, reaction(channel, message, emoji), true, nil, nil)
}

// Unreact takes away what React put there.
func (c *Client) Unreact(ctx context.Context, channel, message, emoji string) error {
	return c.do(ctx, http.MethodDelete, reaction(channel, message, emoji), true, nil, nil)
}

func reaction(channel, message, emoji string) string {
	return "/channels/" + url.PathEscape(channel) + "/messages/" + url.PathEscape(message) + "/reactions/" + url.PathEscape(emoji) + "/@me"
}

// Defer tells Discord that the answer to a command comes later, and that only
// whoever sent the command sees it.
func (c *Client) Defer(ctx context.Context, id, token string) error {
	const deferred = 5
	return c.do(ctx, http.MethodPost, "/interactions/"+url.PathEscape(id)+"/"+url.PathEscape(token)+"/callback", false,
		map[string]any{"type": deferred, "data": map[string]int{"flags": Ephemeral}}, nil)
}

// Answer replaces what Defer showed.
func (c *Client) Answer(ctx context.Context, application, token string, p Post) error {
	return c.do(ctx, http.MethodPatch, "/webhooks/"+url.PathEscape(application)+"/"+url.PathEscape(token)+"/messages/@original", false, p, nil)
}

// Follow sends another message after Answer.
func (c *Client) Follow(ctx context.Context, application, token string, p Post) error {
	return c.do(ctx, http.MethodPost, "/webhooks/"+url.PathEscape(application)+"/"+url.PathEscape(token), false, p, nil)
}

type gatewayInfo struct {
	URL    string `json:"url"`
	Starts struct {
		Remaining int   `json:"remaining"`
		After     int64 `json:"reset_after"` // milliseconds
	} `json:"session_start_limit"`
}

func (c *Client) gateway(ctx context.Context) (g gatewayInfo, err error) {
	return g, c.do(ctx, http.MethodGet, "/gateway/bot", true, nil, &g)
}
