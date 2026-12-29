package files

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/webapi"

	"github.com/aurimasniekis/go-spacemate/internal/settings"
)

// Files come in and go out through temporary files, so that a slow connection
// holds room on the disk and not in memory.
const (
	// uploadsOfOne is how many files one person can upload at the same time.
	uploadsOfOne = 3
	// uploadBytes bounds what all uploads hold on the disk.
	uploadBytes = 512 * mb
	// downloadBytesOfOne and downloadBytes bound what downloads hold there.
	downloadBytesOfOne = 2 * settings.MaxFileMB * mb
	downloadBytes      = 512 * mb
	// slowest is the speed, in bytes a second, that a transfer must keep on
	// average: 256 kbit/s, less than a poor phone connection gives.
	slowest = 32 << 10
	// formRoom is what a multipart form has besides the file.
	formRoom = 64 << 10
	// patience is how long a transfer waits for its turn.
	patience = 30 * time.Second
)

// transferTime is how long a transfer of size bytes may take, either way. That
// nothing moves for a while ends it earlier, see the server.
func transferTime(size int64) time.Duration {
	return time.Minute + time.Duration(size/slowest)*time.Second
}

// share bounds what runs at once, for one person and for all.
type share struct {
	count              int // of one person; 0: no limit
	ofOne, ofAll, held int64
	mu                 sync.Mutex
	counts             map[string]int
	bytes              map[string]int64
	changed            chan struct{}
}

func newShare(count int, ofOne, ofAll int64) *share {
	return &share{count: count, ofOne: ofOne, ofAll: ofAll, counts: map[string]int{}, bytes: map[string]int64{}, changed: make(chan struct{})}
}

// take reserves n bytes for person, if there is room. own says that it is the
// person's own limit that is reached, and changed is closed when that may have
// changed.
func (s *share) take(person string, n int64) (free func(), own bool, changed <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.count > 0 && s.counts[person] >= s.count || s.bytes[person]+n > s.ofOne {
		return nil, true, s.changed
	}
	if s.held+n > s.ofAll {
		return nil, false, s.changed
	}
	s.counts[person]++
	s.bytes[person] += n
	s.held += n
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.held -= n
		s.bytes[person] -= n
		if s.counts[person]--; s.counts[person] == 0 {
			delete(s.counts, person)
			delete(s.bytes, person)
		}
		close(s.changed)
		s.changed = make(chan struct{})
	}), false, nil
}

// wait is take that waits for room.
func (s *share) wait(ctx context.Context, person string, n int64) (free func(), err error) {
	for {
		free, _, changed := s.take(person, n)
		if free != nil {
			return free, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

//nolint:gochecknoglobals // sentinels
var (
	errBusy      = &apperr.Error{Code: apperr.CodeUnavailable, Message: "the server is busy with other files; try again in a moment", RetryAfter: 10 * time.Second}
	errManyOfOne = &apperr.Error{Code: apperr.CodeRateLimited, Message: "you are uploading several files already; try again when one is done", RetryAfter: 10 * time.Second}
)

// temporary returns an empty file that is gone once it is closed, or with the
// server.
func (s *Service) temporary() (*os.File, error) {
	f, err := os.CreateTemp(s.dir, "transfer-*")
	if err != nil {
		return nil, err
	}
	// Where an open file cannot be removed, close does it.
	_ = os.Remove(f.Name())
	return f, nil
}

func discard(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}

// Open copies what is stored of a file, or of the preview of an image, to a
// temporary file, and returns that at its start with its type. The caller has
// checked who asks, and closes the file. One file at a time is read from the
// database, see memory.go.
func (s *Service) Open(ctx context.Context, id string, preview bool) (out *os.File, mediaType string, err error) {
	free, err := slot(ctx, s.loading)
	if err != nil {
		return nil, "", err
	}
	defer free()
	f, err := get(ctx, s.st.Read(), id)
	if err != nil {
		return nil, "", err
	}
	mediaType = f.MediaType
	column := "content"
	if preview {
		if f.Kind != Image {
			return nil, "", apperr.New(apperr.CodeNotFound, "this file has no preview")
		}
		var own bool
		err := s.st.Read().QueryRowContext(ctx, `SELECT preview IS NOT NULL FROM file_contents WHERE file_id = ?`, id).Scan(&own)
		if errors.Is(err, sql.ErrNoRows) {
			err = errGone
		}
		if err != nil {
			return nil, "", err
		}
		if own {
			column, mediaType = "preview", "image/jpeg"
		}
	}
	rows, err := s.st.Read().QueryContext(ctx, `SELECT `+column+` FROM file_contents WHERE file_id = ?`, id)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return nil, "", errors.Join(rows.Err(), errGone)
	}
	var b sql.RawBytes // not copied once more
	if err := rows.Scan(&b); err != nil {
		return nil, "", err
	}
	// First the rows are closed, then the memory can be given back.
	n := int64(len(b))
	defer func() {
		_ = rows.Close()
		s.used(2 * n)
	}()
	if out, err = s.temporary(); err != nil {
		return nil, "", err
	}
	if _, err = out.Write(b); err == nil {
		_, err = out.Seek(0, io.SeekStart)
	}
	if err != nil {
		discard(out)
		return nil, "", err
	}
	return out, mediaType, nil
}

// Serve answers with a file. The caller has checked that person, who asks, may
// see it. Only an image is shown by a browser; everything else is a download
// that it neither shows nor runs.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, person string, f File, preview bool) {
	if f.State != Stored {
		_ = apperr.WriteProblem(w, r, errGone)
		return
	}
	preview = preview && f.Kind == Image
	etag := f.SHA256
	if preview {
		etag += "-preview"
	}
	etag = `"` + etag + `"`
	mediaType, disposition := "application/octet-stream", "attachment"
	if f.Kind == Image {
		mediaType, disposition = f.MediaType, "inline"
	}
	h := w.Header()
	headers := func() {
		// Asked again every time, so that access is checked every time.
		h.Set("Cache-Control", "private, no-cache")
		h.Set("ETag", etag)
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("X-Content-Type-Options", "nosniff")
	}
	if strings.Contains(r.Header.Get("If-None-Match"), etag) {
		headers()
		w.WriteHeader(http.StatusNotModified)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), patience)
	defer cancel()
	size := max(f.Size, 1)
	if preview {
		size = previewBytes // the most one has
	}
	free, err := s.downloads.wait(ctx, person, size)
	if err == nil {
		defer free()
		var body *os.File
		var stored string
		if body, stored, err = s.Open(ctx, f.ID, preview); err == nil {
			defer discard(body)
			if preview {
				mediaType = stored
			}
			headers()
			h.Set("Content-Type", mediaType)
			name := f.Name
			if stored == "image/jpeg" && f.MediaType != stored {
				name = strings.TrimSuffix(name, ext(name)) + ".jpg"
			}
			if d := mime.FormatMediaType(disposition, map[string]string{"filename": name}); d != "" {
				disposition = d
			}
			h.Set("Content-Disposition", disposition)
			// The server only asks that something moves, which a trickle
			// meets for days while it holds room.
			http.ServeContent(&until{ResponseWriter: w, end: time.Now().Add(s.downloadTime(size))}, r, "", time.Time{}, body)
			return
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = errBusy
	}
	_ = apperr.WriteProblem(w, r, err)
}

// until is a response that ends at a time, however far it got. It is not a
// write deadline: the server sets its own before every write.
type until struct {
	http.ResponseWriter
	end time.Time
}

func (u *until) Write(p []byte) (int, error) {
	if time.Now().After(u.end) {
		return 0, os.ErrDeadlineExceeded
	}
	return u.ResponseWriter.Write(p)
}

func ext(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[i:]
	}
	return ""
}

// Limits is what somebody should know before adding a file.
type Limits struct {
	FileBytes    int64 `json:"file_bytes" doc:"The most one file may have"`
	MessageFiles int   `json:"message_files" doc:"The most files of one message"`
	TaskFiles    int   `json:"task_files" doc:"The most files of one task"`
}

// upload takes one file of a multipart form and keeps it for its uploader
// until it is used. Who may call it is checked before, so nothing of the body
// of anybody else is read.
func (s *Service) upload(w http.ResponseWriter, r *http.Request) {
	p, _ := webapi.PrincipalFrom(r.Context())
	f, err := s.receive(w, r, p.UserID)
	if err != nil {
		_ = apperr.WriteProblem(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(f)
}

func (s *Service) receive(w http.ResponseWriter, r *http.Request, person string) (f File, err error) {
	cfg, err := settings.Files.Get(r.Context(), s.st.Read())
	if err != nil {
		return f, err
	}
	most := int64(cfg.FileMB) * mb
	size := r.ContentLength
	if size > most+formRoom {
		return f, tooLarge(cfg)
	}
	if size < 0 {
		size = most + formRoom
	}
	free, own, _ := s.uploads.take(person, size)
	switch {
	case own:
		return f, errManyOfOne
	case free == nil:
		return f, errBusy
	}
	defer free()
	// In place of the server's time for a request, which is for small ones.
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(transferTime(size))); err != nil {
		return f, err
	}
	r.Body = http.MaxBytesReader(w, r.Body, most+formRoom)
	body, err := s.temporary()
	if err != nil {
		return f, err
	}
	defer discard(body)
	name, n, err := readForm(r, body)
	var disk *fs.PathError
	var late net.Error
	var over *http.MaxBytesError
	var known *apperr.Error
	switch {
	case errors.As(err, &over) || err == nil && n > most:
		return f, tooLarge(cfg)
	case errors.As(err, &late) && late.Timeout():
		return f, apperr.New(apperr.CodeInvalid, "the file came too slowly; try again on a better connection")
	case errors.As(err, &disk), errors.As(err, &known):
		return f, err
	case err != nil:
		return f, apperr.New(apperr.CodeInvalid, "the upload broke off; try again")
	}
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return f, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	f, err = s.Save(ctx, person, name, n, body)
	if errors.Is(err, context.DeadlineExceeded) {
		err = errBusy
	}
	return f, err
}

// readForm copies the file of the form to out.
func readForm(r *http.Request, out io.Writer) (name string, n int64, err error) {
	wrong := apperr.New(apperr.CodeInvalid, "send one file as multipart/form-data, in the field file")
	form, err := r.MultipartReader()
	if err != nil {
		return "", 0, wrong
	}
	part, err := form.NextPart()
	if err != nil {
		return "", 0, err
	}
	if part.FormName() != "file" {
		return "", 0, wrong
	}
	if n, err = io.Copy(out, part); err != nil {
		return "", 0, err
	}
	name = part.FileName()
	switch _, err := form.NextPart(); {
	case err == nil:
		return "", 0, wrong
	case !errors.Is(err, io.EOF):
		return "", 0, err
	}
	// To the very end, or the server takes the body for unread.
	_, err = io.Copy(io.Discard, r.Body)
	return name, n, err
}
