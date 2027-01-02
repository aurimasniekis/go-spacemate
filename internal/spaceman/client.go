// Package spaceman is a client of the part of SpaceMan's HTTP API that
// SpaceMate uses. SpaceMan has no published Go client; this follows its
// api/openapi.json and is tested against a real SpaceMan (see
// docs/spaceman-integration.md).
package spaceman

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	timeout       = 20 * time.Second
	uploadTimeout = 2 * time.Minute
	maxBody       = 8 << 20
)

// Client calls one SpaceMan with one API token.
type Client struct {
	base, token string
	http        *http.Client
	// asking uses every connection once; see Ask.
	asking *http.Client
}

// New returns a client of the SpaceMan at base, its origin.
func New(base, token string) *Client {
	through := func(t *http.Transport) *http.Client {
		return &http.Client{
			Timeout:   timeout,
			Transport: t,
			// A redirect would send the token somewhere nobody configured.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &Client{base: strings.TrimRight(base, "/") + "/api/v1", token: token, http: through(transport()), asking: through(freshTransport())}
}

// transport is shared by all clients, so that connections are used again.
var transport = sync.OnceValue(newTransport) //nolint:gochecknoglobals // one pool of connections

// freshTransport opens a connection for every request. Go sends a request with an
// Idempotency-Key again by itself when a connection it used before breaks, and
// when that second try cannot connect it reports only this: a request that
// arrived would look like one that never left.
//
//nolint:gochecknoglobals // it holds no connections
var freshTransport = sync.OnceValue(func() *http.Transport {
	t := newTransport()
	t.DisableKeepAlives = true
	return t
})

// newTransport is the default transport, and it types the refusal of a proxy,
// which Go only reports as text.
func newTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, res *http.Response) error {
		if res.StatusCode != http.StatusOK {
			return &proxyError{status: res.StatusCode}
		}
		return nil
	}
	return t
}

// proxyError says that a proxy did not open the way to SpaceMan. It names no
// address.
type proxyError struct{ status int }

func (e *proxyError) Error() string {
	return fmt.Sprintf("the proxy refused the connection with status %d", e.status)
}

// Fingerprint names the token without revealing it. SpaceMan keeps
// idempotency keys and "own" items per token, so it matters which one sent.
func (c *Client) Fingerprint() string {
	sum := sha256.Sum256([]byte(c.token))
	return hex.EncodeToString(sum[:8])
}

// Error is an answer that is not a success.
type Error struct {
	Status     int
	Code       string `json:"code"`
	Title      string `json:"title"`
	Detail     string `json:"detail"`
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	msg := e.Detail
	if msg == "" {
		msg = e.Title
	}
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	return fmt.Sprintf("SpaceMan answered %d: %s", e.Status, msg)
}

// Status returns the HTTP status of a SpaceMan answer, or 0.
func Status(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// NotSent reports whether the request certainly did not reach SpaceMan: there
// was no connection to it, or none that could be trusted.
func NotSent(err error) bool {
	var op *net.OpError
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var proxy *proxyError
	return errors.As(err, &dns) || errors.As(err, &cert) || errors.As(err, &proxy) ||
		errors.As(err, &op) && (op.Op == "dial" || op.Op == "proxyconnect")
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, header http.Header, in, out any) error {
	return c.through(ctx, c.http, method, path, query, header, in, out)
}

func (c *Client) through(ctx context.Context, client *http.Client, method, path string, query url.Values, header http.Header, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.send(client, req, out)
}

// send makes a request with the token and reads the answer into out.
func (c *Client) send(client *http.Client, req *http.Request, out any) error {
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		e := &Error{}
		_ = json.Unmarshal(raw, e) // a proxy's answer is not a problem document
		e.Status = res.StatusCode
		if s, perr := time.ParseDuration(res.Header.Get("Retry-After") + "s"); perr == nil {
			e.RetryAfter = s
		}
		return e
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// Space is a space as SpaceMan lists it. Its goals and standing instructions
// are for agents and may describe the operator's machines, so SpaceMate does
// not even decode them.
type Space struct {
	ID          string    `json:"id"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	State       string    `json:"state"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type list[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor"`
}

// Spaces lists the spaces the token sees.
func (c *Client) Spaces(ctx context.Context) ([]Space, error) {
	var out list[Space]
	err := c.do(ctx, http.MethodGet, "/spaces", nil, nil, nil, &out)
	return out.Items, err
}

// Space returns one space.
func (c *Client) Space(ctx context.Context, id string) (Space, error) {
	var out Space
	err := c.do(ctx, http.MethodGet, "/spaces/"+url.PathEscape(id), nil, nil, nil, &out)
	return out, err
}

// InboxItem is an item of a space's inbox.
type InboxItem struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	Status        string    `json:"status"`
	StatusReason  string    `json:"status_reason"`
	LinkedKind    string    `json:"linked_kind"`
	LinkedID      string    `json:"linked_id"`
	CorrelationID string    `json:"correlation_id"`
	ReceivedAt    time.Time `json:"received_at"`
	// RequesterFiles are what an agent handed over for the linked task. Only
	// InboxItem has them, from SpaceMan 0.1.35 on, and leaves out an empty list.
	RequesterFiles RequesterFiles `json:"requester_files"`
	// TakenBack are the files of the linked task that are not handed over any
	// more. A SpaceMan after 0.1.35 has the field, also when it is empty, and
	// then always the list above too.
	TakenBack TakenBack `json:"requester_files_taken_back"`
}

// RequesterFiles is the list of an item, read on its own: what cannot be read
// of it must not take the rest of the item with it.
type RequesterFiles struct {
	// Sent says that the answer has the field.
	Sent  bool
	Files []RequesterFile
	// Unreadable says that the list, or an entry of it, could not be read, so
	// Files may not be all.
	Unreadable bool
}

// UnmarshalJSON never fails. A null, which SpaceMan does not send, is not read
// as an empty list.
func (l *RequesterFiles) UnmarshalJSON(raw []byte) error {
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		*l = RequesterFiles{Sent: true, Unreadable: true}
		return nil //nolint:nilerr // the error is kept as Unreadable
	}
	*l = RequesterFiles{Sent: true}
	for _, e := range entries {
		var f RequesterFile
		// A null entry reads as nothing, without an error.
		if json.Unmarshal(e, &f) != nil || f.AttachmentID == "" {
			l.Unreadable = true
			continue
		}
		l.Files = append(l.Files, f)
	}
	return nil
}

// TakenBack is the list of files taken back. One that cannot be read as a whole
// says nothing: what it names is deleted.
type TakenBack struct {
	// Sent says that SpaceMan has the field.
	Sent    bool
	Entries []TakenBackFile
}

// UnmarshalJSON never fails.
func (l *TakenBack) UnmarshalJSON(raw []byte) error {
	var entries []TakenBackFile
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		*l = TakenBack{}
		return nil //nolint:nilerr // ignored, as said above
	}
	*l = TakenBack{Sent: true, Entries: entries}
	return nil
}

// TakenBackFile names a file that somebody took back.
type TakenBackFile struct {
	AttachmentID string `json:"attachment_id"`
	TaskID       string `json:"task_id"`
}

// RequesterFile is a file handed over for whoever asked. Its name and caption
// are untrusted.
type RequesterFile struct {
	AttachmentID string    `json:"attachment_id"`
	TaskID       string    `json:"task_id"`
	Name         string    `json:"name"`
	Size         int64     `json:"size"`
	SHA256       string    `json:"sha256"`
	Caption      string    `json:"caption"`
	HandedOverAt time.Time `json:"handed_over_at"`
}

// Download writes the content of an attachment to w. A token with
// attachment:read_own gets those handed over for its own items; 404 says that it
// was taken back, or that the token may not. The address is made from the
// settings and the IDs only, no redirect is followed, and ctx bounds the time.
func (c *Client) Download(ctx context.Context, space, id string, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/spaces/"+url.PathEscape(space)+"/attachments/"+url.PathEscape(id)+"/content", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	// As stored, or its size and hash would not be the announced ones.
	req.Header.Set("Accept-Encoding", "identity")
	slow := *c.http
	slow.Timeout = 0
	res, err := slow.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		e := &Error{Status: res.StatusCode}
		if s, perr := time.ParseDuration(res.Header.Get("Retry-After") + "s"); perr == nil {
			e.RetryAfter = s
		}
		return e
	}
	_, err = io.Copy(w, res.Body)
	return err
}

// Version is the version of SpaceMan.
func (c *Client) Version(ctx context.Context) (string, error) {
	var out struct {
		Version string `json:"version"`
	}
	err := c.do(ctx, http.MethodGet, "/system/info", nil, nil, nil, &out)
	return out.Version, err
}

// NewInboxItem is what CreateInboxItem sends.
type NewInboxItem struct {
	Title         string `json:"title"`
	Body          string `json:"body"`
	ContentType   string `json:"content_type"`
	Urgency       string `json:"urgency"`
	CorrelationID string `json:"correlation_id"`
	// AttachmentIDs are uploads of the same space, at most 20. The key of the
	// item covers them too.
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
}

// NewAttachment is a file that Upload sends.
type NewAttachment struct {
	Name, MediaType string
	Size            int64
	Content         io.Reader
}

// Upload stores a file in a space and returns its ID there. It needs the
// permission attachment:write. SpaceMan answers a repeated key with the first
// upload for 24 hours, and compares only the name and the size, so every file
// needs a key of its own. An upload that no item uses is gone after 24 hours.
func (c *Client) Upload(ctx context.Context, space, key string, f NewAttachment) (id string, err error) {
	var frame bytes.Buffer
	form := multipart.NewWriter(&frame)
	if _, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {multipart.FileContentDisposition("file", f.Name)}, "Content-Type": {f.MediaType},
	}); err != nil {
		return "", err
	}
	start := frame.Len()
	if err := form.Close(); err != nil {
		return "", err
	}
	b := frame.Bytes()
	body := io.MultiReader(bytes.NewReader(b[:start]), io.LimitReader(f.Content, f.Size), bytes.NewReader(b[start:]))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/spaces/"+url.PathEscape(space)+"/attachments", body)
	if err != nil {
		return "", err
	}
	req.ContentLength = int64(len(b)) + f.Size
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Idempotency-Key", key)
	// A refusal comes before the content is sent, not in the middle of it.
	req.Header.Set("Expect", "100-continue")
	slow := *c.http
	slow.Timeout = uploadTimeout
	var out struct {
		ID string `json:"id"`
	}
	if err := c.send(&slow, req, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("SpaceMan's answer names no attachment")
	}
	return out.ID, nil
}

// CreateInboxItem files an item. SpaceMan answers a repeated key of the same
// token with the first item for 24 hours.
func (c *Client) CreateInboxItem(ctx context.Context, space, key string, in NewInboxItem) (InboxItem, error) {
	var out InboxItem
	err := c.do(ctx, http.MethodPost, "/spaces/"+url.PathEscape(space)+"/inbox", nil, http.Header{"Idempotency-Key": {key}}, in, &out)
	if err == nil && out.ID == "" {
		err = errors.New("SpaceMan's answer names no inbox item")
	}
	return out, err
}

// InboxItem returns an item; a token with inbox:read_own sees its own only.
func (c *Client) InboxItem(ctx context.Context, space, id string) (InboxItem, error) {
	var out InboxItem
	err := c.do(ctx, http.MethodGet, "/spaces/"+url.PathEscape(space)+"/inbox/"+url.PathEscape(id), nil, nil, nil, &out)
	return out, err
}

// maxInboxPages bounds the search for an item: 50 pages of 200.
const maxInboxPages = 50

// ErrTooMany says that a search gave up before the end of the list.
var ErrTooMany = errors.New("the inbox is too long to search completely")

// FindInboxItem looks for the item with a correlation ID, newest first, back
// to the time since. It returns nil when there certainly is none.
func (c *Client) FindInboxItem(ctx context.Context, space, correlation string, since time.Time) (*InboxItem, error) {
	q := url.Values{"limit": {"200"}}
	for range maxInboxPages {
		var out list[InboxItem]
		if err := c.do(ctx, http.MethodGet, "/spaces/"+url.PathEscape(space)+"/inbox", q, nil, nil, &out); err != nil {
			return nil, err
		}
		for _, it := range out.Items {
			if it.CorrelationID == correlation {
				return &it, nil
			}
			if !it.ReceivedAt.IsZero() && it.ReceivedAt.Before(since) {
				return nil, nil
			}
		}
		if out.NextCursor == "" {
			return nil, nil
		}
		q.Set("cursor", out.NextCursor)
	}
	return nil, ErrTooMany
}

// Task is a task of a space's queue.
type Task struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	// Result is what the agent wrote at the end, for its space: internal until a
	// reviewer decides otherwise.
	Result string `json:"result"`
}

// Task returns a task; a token with queue:read_own sees those its own inbox
// items are linked to.
func (c *Client) Task(ctx context.Context, space, id string) (Task, error) {
	var out Task
	err := c.do(ctx, http.MethodGet, "/spaces/"+url.PathEscape(space)+"/tasks/"+url.PathEscape(id), nil, nil, nil, &out)
	return out, err
}

// MemoryRoles lists the roles whose memory SpaceMan keeps for a space.
func (c *Client) MemoryRoles(ctx context.Context, space string) ([]string, error) {
	var out list[struct {
		Role string `json:"role"`
	}]
	err := c.do(ctx, http.MethodGet, "/spaces/"+url.PathEscape(space)+"/memory", nil, nil, nil, &out)
	roles := []string{}
	for _, m := range out.Items {
		roles = append(roles, m.Role)
	}
	return roles, err
}

// MemoryFiles lists the files of a role's memory.
func (c *Client) MemoryFiles(ctx context.Context, space, role string) ([]string, error) {
	var out list[string]
	err := c.do(ctx, http.MethodGet, "/spaces/"+url.PathEscape(space)+"/memory/"+url.PathEscape(role)+"/files", nil, nil, nil, &out)
	return out.Items, err
}

// MemoryFile returns a file of a role's memory. Agents wrote it: it is
// untrusted content.
func (c *Client) MemoryFile(ctx context.Context, space, role, path string) (string, error) {
	var out struct {
		Content string `json:"content"`
	}
	err := c.do(ctx, http.MethodGet, "/spaces/"+url.PathEscape(space)+"/memory/"+url.PathEscape(role)+"/file", url.Values{"path": {path}}, nil, nil, &out)
	return out.Content, err
}
