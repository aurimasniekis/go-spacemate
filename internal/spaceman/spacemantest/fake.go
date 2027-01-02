// Package spacemantest is a stand-in for SpaceMan for tests and the demo. It
// answers like the real one in what SpaceMate uses; the contract test in
// internal/spaceman runs against both.
package spacemantest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/ulid"
)

// Tokens the stand-in accepts.
const (
	ReadToken  = "spaceman_at_read"
	InboxToken = "spaceman_at_inbox"
	AskToken   = "spaceman_at_ask"
)

// Item is an inbox item it holds.
type Item struct {
	ID            string    `json:"id"`
	SpaceID       string    `json:"space_id"`
	Title         string    `json:"title"`
	Body          string    `json:"body"`
	Urgency       string    `json:"urgency"`
	Status        string    `json:"status"`
	StatusReason  string    `json:"status_reason,omitempty"`
	LinkedKind    string    `json:"linked_kind,omitempty"`
	LinkedID      string    `json:"linked_id,omitempty"`
	CorrelationID string    `json:"correlation_id,omitempty"`
	ReceivedAt    time.Time `json:"received_at"`
	// AttachmentIDs are what was sent, Attachments what the answer lists.
	AttachmentIDs []string     `json:"attachment_ids,omitempty"`
	Attachments   []Attachment `json:"attachments,omitempty"`
	// RequesterFiles are what was handed over for the linked task, in the
	// answer for one item only.
	RequesterFiles any `json:"requester_files,omitempty"`
	TakenBack      any `json:"requester_files_taken_back,omitempty"`
	token          string
}

// Attachment is a file it holds.
type Attachment struct {
	ID      string `json:"id"`
	SpaceID string `json:"space_id"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Mime    string `json:"mime"`
	SHA256  string `json:"sha256"`
	token   string
}

// maxUpload is the default limit of SpaceMan.
const maxUpload = 25 << 20

// Space is a space it lists.
type Space struct {
	ID          string    `json:"id"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Goals       string    `json:"goals"`
	State       string    `json:"state"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Fake is a running stand-in.
type Fake struct {
	mu     sync.Mutex
	spaces []Space
	items  []*Item
	keys   map[string]string // token and key to item and body
	bodies map[string]string
	tasks  map[string]map[string]string
	files  map[string]string // space/role/path
	posts  int
	// uploads are the attachments, by ID.
	uploads     map[string]Attachment
	uploadKeys  map[string]Attachment // token and key
	uploadTries int
	noUploads   bool
	hidden      bool
	uploadFault func(w http.ResponseWriter, r *http.Request, before bool) bool
	// fault, when set, may answer a creation instead. before says the item
	// is not stored yet.
	fault     func(w http.ResponseWriter, before bool) bool
	inquiries inquiries
	handOvers
}

// New returns a stand-in with the given spaces.
func New(spaces ...Space) *Fake {
	return &Fake{spaces: spaces, inquiries: newInquiries(), keys: map[string]string{}, bodies: map[string]string{}, tasks: map[string]map[string]string{}, files: map[string]string{},
		uploads: map[string]Attachment{}, uploadKeys: map[string]Attachment{}, handOvers: newHandOvers()}
}

// Serve starts it for a test and returns its address.
func (f *Fake) Serve(tb testing.TB) string {
	srv := httptest.NewServer(f.Handler())
	tb.Cleanup(srv.Close)
	return srv.URL
}

// File puts a file in the memory of a role.
func (f *Fake) File(space, role, path, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[space+"/"+role+"/"+path] = content
}

// Fault makes creations go wrong; nil: they work again.
func (f *Fake) Fault(fault func(w http.ResponseWriter, before bool) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fault = fault
}

// UploadFault makes uploads go wrong, as Fault does for items. Before says that
// nothing of the file was read yet.
func (f *Fake) UploadFault(fault func(w http.ResponseWriter, r *http.Request, before bool) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uploadFault = fault
}

// Grant gives the inbox token the permission attachment:write, or takes it.
func (f *Fake) Grant(uploads bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noUploads = !uploads
}

// Hide leaves all items out of the list, as if they arrived a moment later.
func (f *Fake) Hide(hidden bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hidden = hidden
}

// Uploads returns how many uploads were tried, and how many files are there.
func (f *Fake) Uploads() (tried, stored int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.uploadTries, len(f.uploads)
}

// Forget removes the uploads and keys that are not used by an item, as SpaceMan
// does after 24 hours.
func (f *Fake) Forget() {
	f.mu.Lock()
	defer f.mu.Unlock()
	used := map[string]bool{}
	for _, i := range f.items {
		for _, id := range i.AttachmentIDs {
			used[id] = true
		}
	}
	for id := range f.uploads {
		if !used[id] {
			delete(f.uploads, id)
		}
	}
	clear(f.uploadKeys)
}

// Items returns what arrived.
func (f *Fake) Items() []Item {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Item{}
	for _, i := range f.items {
		out = append(out, *i)
	}
	return out
}

// Posts is how many creations were requested.
func (f *Fake) Posts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.posts
}

// Triage changes an item as an operator or agent would; task, unless empty,
// is the status of a task linked to it.
func (f *Fake) Triage(correlation, status, reason, task string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, i := range f.items {
		if i.CorrelationID != correlation {
			continue
		}
		i.Status, i.StatusReason = status, reason
		if task != "" {
			if i.LinkedID == "" {
				i.LinkedKind, i.LinkedID = "task", must("tsk")
			}
			f.tasks[i.LinkedID] = map[string]string{"id": i.LinkedID, "title": i.Title, "status": task, "result": f.tasks[i.LinkedID]["result"]}
		}
	}
}

// Unlink takes the task from an item, so that Triage links another one.
func (f *Fake) Unlink(correlation string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, i := range f.items {
		if i.CorrelationID == correlation {
			i.LinkedKind, i.LinkedID = "", ""
		}
	}
}

// Result writes the result of the task that Triage linked to an item.
func (f *Fake) Result(correlation, result string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, i := range f.items {
		if t := f.tasks[i.LinkedID]; i.CorrelationID == correlation && t != nil {
			t["result"] = result
		}
	}
}

func must(prefix string) string {
	id, err := ulid.NewPrefixed(prefix)
	if err != nil {
		panic(err)
	}
	return id
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, code, detail string) {
	answer(w, status, map[string]any{"status": status, "code": code, "title": http.StatusText(status), "detail": detail})
}

// Handler serves the API.
func (f *Fake) Handler() http.Handler {
	mux := http.NewServeMux()
	const p = "/api/v1/spaces"
	read := func(h func(w http.ResponseWriter, r *http.Request)) http.HandlerFunc { return f.guard(h, ReadToken) }
	both := func(h func(w http.ResponseWriter, r *http.Request)) http.HandlerFunc { return f.guard(h, InboxToken) }
	mux.HandleFunc("GET "+p, read(func(w http.ResponseWriter, _ *http.Request) { answer(w, 200, map[string]any{"items": f.spaces}) }))
	mux.HandleFunc("GET "+p+"/{space}", read(func(w http.ResponseWriter, r *http.Request) {
		if i := f.index(r); i >= 0 {
			answer(w, 200, f.spaces[i])
			return
		}
		problem(w, 404, "not_found", "no such space")
	}))
	mux.HandleFunc("GET "+p+"/{space}/memory", read(func(w http.ResponseWriter, r *http.Request) {
		roles := []map[string]string{}
		seen := map[string]bool{}
		for _, k := range f.paths(r.PathValue("space") + "/") {
			if role, _, _ := strings.Cut(k, "/"); !seen[role] {
				seen[role] = true
				roles = append(roles, map[string]string{"role": role})
			}
		}
		answer(w, 200, map[string]any{"available": true, "items": roles})
	}))
	mux.HandleFunc("GET "+p+"/{space}/memory/{role}/files", read(func(w http.ResponseWriter, r *http.Request) {
		answer(w, 200, map[string]any{"items": f.paths(r.PathValue("space") + "/" + r.PathValue("role") + "/")})
	}))
	mux.HandleFunc("GET "+p+"/{space}/memory/{role}/file", read(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Query().Get("path")
		if c, ok := f.files[r.PathValue("space")+"/"+r.PathValue("role")+"/"+path]; ok {
			answer(w, 200, map[string]string{"path": path, "content": c})
			return
		}
		problem(w, 404, "not_found", "no such file")
	}))
	f.handleInquiries(mux, p)
	f.handleHandOvers(mux, p, both)
	mux.HandleFunc("POST "+p+"/{space}/inbox", both(f.create))
	mux.HandleFunc("POST "+p+"/{space}/attachments", both(f.upload))
	mux.HandleFunc("GET "+p+"/{space}/inbox", both(func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		skip, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
		own := []*Item{}
		for _, i := range slices.Backward(f.items) {
			if i.SpaceID == r.PathValue("space") && i.token == bearer(r) && !f.hidden {
				own = append(own, i)
			}
		}
		own = own[min(skip, len(own)):]
		out := map[string]any{"items": own[:min(max(limit, 1), len(own))]}
		if len(own) > limit {
			out["next_cursor"] = strconv.Itoa(skip + limit)
		}
		answer(w, 200, out)
	}))
	mux.HandleFunc("GET "+p+"/{space}/inbox/{item}", both(func(w http.ResponseWriter, r *http.Request) {
		for _, i := range f.items {
			if i.ID == r.PathValue("item") && i.SpaceID == r.PathValue("space") && i.token == bearer(r) {
				one := *i
				f.says(&one)
				f.answerItem(w, one)
				return
			}
		}
		problem(w, 404, "not_found", "no such inbox item")
	}))
	mux.HandleFunc("GET "+p+"/{space}/tasks/{task}", both(func(w http.ResponseWriter, r *http.Request) {
		if t, ok := f.tasks[r.PathValue("task")]; ok {
			answer(w, 200, t)
			return
		}
		problem(w, 404, "not_found", "no such task")
	}))
	return mux
}

func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// guard lets one token in. Any other token that starts like it stands for a
// replacement of it.
func (f *Fake) guard(h http.HandlerFunc, token string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := bearer(r)
		switch {
		case !known(got):
			problem(w, 401, "unauthenticated", "the token is not valid")
		case strings.HasPrefix(got, AskToken):
			// It has no space:read: what it may not do looks like nothing there.
			problem(w, 404, "not_found", "no such space")
		case !strings.HasPrefix(got, token):
			problem(w, 403, "forbidden", "the token does not grant this")
		default:
			f.mu.Lock()
			defer f.mu.Unlock()
			h(w, r)
		}
	}
}

func known(token string) bool {
	return strings.HasPrefix(token, ReadToken) || strings.HasPrefix(token, InboxToken) || strings.HasPrefix(token, AskToken)
}

func (f *Fake) index(r *http.Request) int {
	return slices.IndexFunc(f.spaces, func(s Space) bool { return s.ID == r.PathValue("space") })
}

func (f *Fake) paths(prefix string) []string {
	out := []string{}
	for k := range f.files {
		if rest, ok := strings.CutPrefix(k, prefix); ok {
			out = append(out, rest)
		}
	}
	slices.Sort(out)
	return out
}

func (f *Fake) create(w http.ResponseWriter, r *http.Request) {
	f.posts++
	if f.index(r) < 0 {
		problem(w, 404, "not_found", "no such space")
		return
	}
	var in Item
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Title == "" {
		problem(w, 422, "validation_failed", "the title is missing")
		return
	}
	in.Attachments = nil
	key, body := bearer(r)+" "+r.Header.Get("Idempotency-Key"), fmt.Sprint(in)
	if id, ok := f.keys[key]; ok {
		if f.bodies[key] != body {
			problem(w, 409, "conflict", "the idempotency key was used with another request")
			return
		}
		for _, i := range f.items {
			if i.ID == id {
				answer(w, 201, i)
			}
		}
		return
	}
	if f.fault != nil && f.fault(w, true) {
		return
	}
	if len(in.AttachmentIDs) > 20 {
		problem(w, 422, "validation_failed", "an item may have at most 20 attachments")
		return
	}
	for _, id := range in.AttachmentIDs {
		a, ok := f.uploads[id]
		if !ok || a.SpaceID != r.PathValue("space") || a.token != bearer(r) {
			problem(w, 422, "validation_failed", "no such attachment: "+id)
			return
		}
		in.Attachments = append(in.Attachments, a)
	}
	in.ID, in.SpaceID, in.Status, in.ReceivedAt, in.token = must("inb"), r.PathValue("space"), "new", time.Now().UTC(), bearer(r)
	f.items = append(f.items, &in)
	f.keys[key], f.bodies[key] = in.ID, body
	if f.fault != nil && f.fault(w, false) {
		return
	}
	answer(w, 201, in)
}

func (f *Fake) upload(w http.ResponseWriter, r *http.Request) {
	f.uploadTries++
	if f.uploadFault != nil && f.uploadFault(w, r, true) {
		return
	}
	// To a narrow token, a missing permission looks like a missing space.
	if f.index(r) < 0 || f.noUploads {
		problem(w, 404, "not_found", "no such space")
		return
	}
	file, head, err := r.FormFile("file")
	if err != nil {
		problem(w, 422, "validation_failed", "the file is missing")
		return
	}
	defer func() { _ = file.Close() }()
	sum := sha256.New()
	n, err := io.Copy(sum, file)
	if err != nil {
		problem(w, 422, "validation_failed", "the file broke off")
		return
	}
	if n > maxUpload {
		problem(w, 422, "validation_failed", "the file is larger than the limit")
		return
	}
	key := bearer(r) + " " + r.Header.Get("Idempotency-Key")
	a, known := f.uploadKeys[key]
	switch {
	case known && (a.SpaceID != r.PathValue("space") || a.Name != head.Filename || a.Size != n):
		problem(w, 409, "conflict", "the idempotency key was used with another request")
		return
	case !known:
		a = Attachment{ID: must("att"), SpaceID: r.PathValue("space"), Name: head.Filename, Size: n, Mime: head.Header.Get("Content-Type"), SHA256: hex.EncodeToString(sum.Sum(nil)), token: bearer(r)}
		f.uploads[a.ID], f.uploadKeys[key] = a, a
	}
	if f.uploadFault != nil && f.uploadFault(w, r, false) {
		return
	}
	answer(w, 201, a)
}
