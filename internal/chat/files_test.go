package chat_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/files"
)

func form(t *testing.T, name string, content []byte) (body []byte, header http.Header) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(content)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), http.Header{"Content-Type": {w.FormDataContentType()}}
}

// got is what a request answered.
type got struct {
	status int
	header http.Header
	body   []byte
}

func send(t *testing.T, c *apptest.Client, method, path string, body io.Reader, header http.Header) got {
	t.Helper()
	res := c.Send(t.Context(), method, path, body, header)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return got{res.StatusCode, res.Header, b}
}

func upload(t *testing.T, c *apptest.Client, name string, content []byte) (f files.File) {
	t.Helper()
	body, h := form(t, name, content)
	res := send(t, c, "POST", "/api/v1/files", bytes.NewReader(body), h)
	if res.status != http.StatusCreated {
		t.Fatalf("upload %s: %d %s", name, res.status, res.body)
	}
	if err := json.Unmarshal(res.body, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// with starts a conversation of c with files.
func (w *world) with(c *apptest.Client, ids ...string) (th chat.Thread) {
	w.t.Helper()
	c.Want(201, "POST", "/api/v1/conversations", map[string]any{"space_id": "orbit", "text": "look", "file_ids": ids}, &th)
	return th
}

func address(th chat.Thread, file string) string {
	return "/api/v1/conversations/" + th.ID + "/files/" + file
}

func picture(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Any file is taken, and only an image comes back as something a browser shows.
func TestFilesAreServedSafely(t *testing.T) {
	t.Parallel()
	w := setup(t)
	contents := map[string][]byte{
		"page.html":  []byte("<!doctype html><script>alert(1)</script>"),
		"icon.svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`),
		"run.exe":    []byte("MZ\x90\x00\x03\x00\x00\x00"),
		"film ü.mp4": []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"),
		"photo.png":  picture(t, 4),
		"large.png":  picture(t, 2400),
		// A name does not make it an image.
		"not.png": []byte("<html></html>"),
	}
	var ids []string
	var names []string
	for name, content := range contents {
		ids, names = append(ids, upload(t, w.sarah, name, content).ID), append(names, name)
	}
	th := w.with(w.sarah, ids...)
	if len(th.Messages) == 0 || len(th.Messages[0].Files) != len(ids) {
		t.Fatalf("files of the message: %+v", th.Messages)
	}
	for i, f := range th.Messages[0].Files {
		if f.ID != ids[i] || f.Name != names[i] {
			t.Errorf("file %d is %s, want %s", i, f.Name, names[i])
		}
		res := send(t, w.sarah, "GET", address(th, f.ID), nil, nil)
		h := res.header
		if res.status != http.StatusOK {
			t.Fatalf("%s: %d %s", f.Name, res.status, res.body)
		}
		for key, want := range map[string]string{"X-Content-Type-Options": "nosniff", "Content-Security-Policy": "default-src 'none'; sandbox", "Cache-Control": "private, no-cache", "Etag": `"` + f.SHA256 + `"`} {
			if h.Get(key) != want {
				t.Errorf("%s: %s is %q, want %q", f.Name, key, h.Get(key), want)
			}
		}
		image := f.Name == "photo.png" || f.Name == "large.png"
		kind, disposition := "application/octet-stream", "attachment; filename"
		if image {
			kind, disposition = "image/png", "inline; filename"
		}
		if h.Get("Content-Type") != kind || !strings.HasPrefix(h.Get("Content-Disposition"), disposition) {
			t.Errorf("%s: served as %q, %q", f.Name, h.Get("Content-Type"), h.Get("Content-Disposition"))
		}
		if !image && !bytes.Equal(res.body, contents[f.Name]) {
			t.Errorf("%s: other content", f.Name)
		}
		if f.Name == "film ü.mp4" && !strings.Contains(h.Get("Content-Disposition"), "filename*=utf-8''film%20%C3%BC.mp4") {
			t.Errorf("the name: %q", h.Get("Content-Disposition"))
		}
		again := send(t, w.sarah, "GET", address(th, f.ID), nil, http.Header{"If-None-Match": {h.Get("Etag")}})
		if again.status != http.StatusNotModified || len(again.body) != 0 {
			t.Errorf("%s asked again: %d, %d bytes", f.Name, again.status, len(again.body))
		}
		preview := send(t, w.sarah, "GET", address(th, f.ID)+"?preview=true", nil, nil)
		switch {
		case f.Name == "large.png":
			if preview.header.Get("Content-Type") != "image/jpeg" || preview.header.Get("Content-Disposition") != "inline; filename=large.jpg" {
				t.Errorf("the preview: %v", preview.header)
			}
		case !image:
			// There is no preview of what is not an image: it is the download.
			if preview.header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(preview.header.Get("Content-Disposition"), "attachment") {
				t.Errorf("%s as a preview: %v", f.Name, preview.header)
			}
		}
	}
}

func TestFilesAreForThoseWhoSeeTheConversation(t *testing.T) {
	t.Parallel()
	w := setup(t)
	var bob struct{ ID string }
	w.admin.Want(201, "POST", "/api/v1/users", map[string]any{"username": "bob", "roles": []string{"viewer"}, "password": apptest.AdminPassword}, &bob)
	w.admin.Want(204, "PUT", "/api/v1/spaces/"+w.orbit.ID+"/members/"+bob.ID, map[string]string{"role": "contributor"}, nil)
	other := w.SignIn("bob", apptest.AdminPassword)

	secret := upload(t, w.sarah, "notes.txt", []byte("mine"))
	// Nobody else can send it, also not by knowing its ID.
	other.Want(422, "POST", "/api/v1/conversations", map[string]any{"space_id": "orbit", "text": "look", "file_ids": []string{secret.ID}}, nil)
	th := w.with(w.sarah, secret.ID)
	elsewhere := w.with(w.sarah)
	path := address(th, secret.ID)

	token := func(space string) *apptest.Client {
		var issued struct {
			Token string `json:"token"`
			ID    string `json:"id"`
		}
		w.sarah.Want(201, "POST", "/api/v1/auth/tokens", map[string]any{"name": "t" + space, "permissions": []map[string]string{{"object": "assistant", "action": "use"}}}, &issued)
		if space != "" {
			w.sarah.Want(204, "PUT", "/api/v1/clients/"+issued.ID+"/policy", map[string]any{"token_id": issued.ID, "space_ids": []string{space}, "inquiry_access": "technical_read_only", "requests_per_hour": 0}, nil)
		}
		return w.WithToken(issued.Token)
	}
	for name, c := range map[string]struct {
		client *apptest.Client
		path   string
		want   int
	}{
		"herself":                      {w.sarah, path, 200},
		"her token":                    {token(""), path, 200},
		"her token for this space":     {token(w.orbit.ID), path, 200},
		"her token for another space":  {token(w.foreman.ID), path, 404},
		"that token reading the talk":  {token(w.foreman.ID), "/api/v1/conversations/" + th.ID, 404},
		"another member":               {other, path, 404},
		"an administrator":             {w.admin, path, 404},
		"signed out":                   {w.Anonymous(), path, 401},
		"through another conversation": {w.sarah, address(elsewhere, secret.ID), 404},
		"a file that is not there":     {w.sarah, address(th, "fil_nothing"), 404},
	} {
		if res := send(t, c.client, "GET", c.path, nil, nil); res.status != c.want {
			t.Errorf("%s: %d, want %d: %s", name, res.status, c.want, res.body)
		}
	}

	// Deleting the conversation removes the file.
	w.sarah.Want(204, "DELETE", "/api/v1/conversations/"+th.ID, nil, nil)
	if _, _, err := w.Files.Open(t.Context(), secret.ID, false); err == nil {
		t.Error("the file is still there")
	}
}

// unread fails the test when the server reads it.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the body of somebody who may not upload was read")
	return 0, io.EOF
}

func TestUploadRefusals(t *testing.T) {
	t.Parallel()
	w := setup(t)
	body, h := form(t, "a.txt", []byte("a"))

	// Who may not upload is told before anything is read.
	for name, c := range map[string]struct {
		client *apptest.Client
		want   int
	}{"signed out": {w.Anonymous(), 401}, "without the CSRF token": {w.sarah.WithoutCSRF(), 403}, "a token without the permission": {w.WithToken(w.sarah.Token("tasks:read")), 403}} {
		req := h.Clone()
		req.Set("Expect", "100-continue")
		res := send(t, c.client, "POST", "/api/v1/files", io.LimitReader(unread{t}, 0), req)
		if res.status != c.want {
			t.Errorf("%s: %d, want %d: %s", name, res.status, c.want, res.body)
		}
	}
	if res := send(t, w.sarah, "POST", "/api/v1/files", bytes.NewReader([]byte("plain")), http.Header{"Content-Type": {"text/plain"}}); res.status != 422 {
		t.Errorf("not a form: %d %s", res.status, res.body)
	}
	if res := send(t, w.sarah, "POST", "/api/v1/files", bytes.NewReader(body[:len(body)-10]), h); res.status != 422 {
		t.Errorf("half a form: %d %s", res.status, res.body)
	}

	w.admin.Put(200, "/api/v1/settings/files", map[string]any{"file_mb": 1, "total_mb": 100, "message_files": 2, "task_files": 20, "person_daily_mb": 0}, nil)
	var limits files.Limits
	w.sarah.Want(200, "GET", "/api/v1/files/limits", nil, &limits)
	if limits.FileBytes != 1<<20 || limits.MessageFiles != 2 {
		t.Errorf("limits %+v", limits)
	}
	// Exactly the limit is taken; one byte more is not, and neither is much more.
	upload(t, w.sarah, "exact", make([]byte, 1<<20))
	for _, size := range []int{1<<20 + 1, 2 << 20} {
		over, oh := form(t, "over", make([]byte, size))
		if res := send(t, w.sarah, "POST", "/api/v1/files", bytes.NewReader(over), oh); res.status != 413 || !strings.Contains(string(res.body), "at most 1 MB") {
			t.Errorf("%d bytes: %d %s", size, res.status, res.body)
		}
	}
	ids := []string{upload(t, w.sarah, "1", []byte("1")).ID, upload(t, w.sarah, "2", []byte("2")).ID, upload(t, w.sarah, "3", []byte("3")).ID}
	w.sarah.Want(422, "POST", "/api/v1/conversations", map[string]any{"space_id": "orbit", "text": "look", "file_ids": ids}, nil)

	// Other routes keep their limit of 4 MB.
	long := `{"space_id":"orbit","text":"` + strings.Repeat("a", 5<<20) + `"}`
	if res := send(t, w.sarah, "POST", "/api/v1/conversations", strings.NewReader(long), http.Header{"Content-Type": {"application/json"}}); res.status != 413 {
		t.Errorf("a long message: %d", res.status)
	}
}

// One person cannot take all the room for uploads.
func TestUploadsOfOneAtOnce(t *testing.T) {
	t.Parallel()
	w := setup(t)
	body, h := form(t, "a.txt", []byte("a"))
	// Three requests that have sent their headers and none of the form. Each is
	// told to go on only when the server reads it, which is after it has its
	// place: from then on all three are held.
	token := w.sarah.Token("assistant:use")
	type waiting struct {
		conn    net.Conn
		answers *bufio.Reader
	}
	var open []waiting
	answer := func(c waiting) int {
		t.Helper()
		res, err := http.ReadResponse(c.answers, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	for i := range 3 {
		conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", strings.TrimPrefix(w.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		// An answer that never comes ends the test, not the run.
		_ = conn.SetDeadline(time.Now().Add(time.Minute))
		open = append(open, waiting{conn, bufio.NewReader(conn)})
		head := fmt.Sprintf("POST /api/v1/files HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nExpect: 100-continue\r\n\r\n", token, h.Get("Content-Type"), len(body))
		if _, err := conn.Write([]byte(head)); err != nil {
			t.Fatal(err)
		}
		if status := answer(open[i]); status != http.StatusContinue {
			t.Fatalf("open upload %d: %d", i+1, status)
		}
	}
	res := send(t, w.sarah, "POST", "/api/v1/files", bytes.NewReader(body), h)
	if res.status != 429 || res.header.Get("Retry-After") == "" || !strings.Contains(string(res.body), "uploading several files") {
		t.Errorf("a fourth upload: %d %s", res.status, res.body)
	}
	// Somebody else goes on.
	upload(t, w.admin, "b.txt", []byte("b"))
	for _, c := range open {
		if _, err := c.conn.Write(body); err != nil {
			t.Fatal(err)
		}
		if status := answer(c); status != http.StatusCreated {
			t.Errorf("an upload that waited for its bytes: %d", status)
		}
	}
	upload(t, w.sarah, "c.txt", []byte("c"))
}

// slowly gives a body with a pause after every piece, as a slow connection does.
type slowly struct {
	r           io.Reader
	piece, read int
	pause       time.Duration
}

func (s *slowly) Read(p []byte) (int, error) {
	if s.read >= s.piece {
		s.read = 0
		time.Sleep(s.pause)
	}
	n, err := s.r.Read(p)
	s.read += n
	return n, err
}

// A large file over a slow connection takes longer than the server gives a
// request, and is taken all the same. Other requests keep that time.
func TestSlowUpload(t *testing.T) {
	t.Parallel()
	w := setup(t)
	srv := httptest.NewUnstartedServer(w.Handler())
	srv.Config.ReadTimeout = 500 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	token := w.sarah.Token("assistant:use")
	post := func(path, contentType string, body io.Reader, size int) (int, error) {
		req, err := http.NewRequestWithContext(t.Context(), "POST", srv.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = int64(size)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", contentType)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer func() { _ = res.Body.Close() }()
		return res.StatusCode, nil
	}
	body, h := form(t, "large.bin", make([]byte, 20<<20))
	start := time.Now()
	// 2 MB at a time, with a pause: about a second and a half in all.
	if status, err := post("/api/v1/files", h.Get("Content-Type"), &slowly{r: bytes.NewReader(body), piece: 2 << 20, pause: 130 * time.Millisecond}, len(body)); status != http.StatusCreated {
		t.Errorf("20 MB slowly: %d, %v", status, err)
	}
	if took := time.Since(start); took < srv.Config.ReadTimeout {
		t.Errorf("not slow: %v", took)
	}
	// Below 4 MB, but in more pieces than the time allows.
	long := []byte(`{"space_id":"orbit","text":"hi"}` + strings.Repeat(" ", 3<<20))
	if status, _ := post("/api/v1/conversations", "application/json", &slowly{r: bytes.NewReader(long), piece: 256 << 10, pause: 130 * time.Millisecond}, len(long)); status == http.StatusCreated {
		t.Error("a slow request of another route was not cut")
	}
}
