package files_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/aurimasniekis/go-x/keyring"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/store"
	"github.com/aurimasniekis/go-spacemate/internal/storetest"
)

type world struct {
	*testing.T
	st *store.Store
	*files.Service
}

func setup(t *testing.T) world {
	st := storetest.Open(t)
	return world{t, st, files.New(st, t.TempDir())}
}

func (w world) exec(query string, args ...any) {
	w.Helper()
	if _, err := w.st.Write().ExecContext(w.Context(), query, args...); err != nil {
		w.Fatal(err)
	}
}

func (w world) limits(change func(*settings.FilesValues)) {
	w.Helper()
	v, err := settings.Files.Get(w.Context(), w.st.Read())
	if err != nil {
		w.Fatal(err)
	}
	change(&v)
	if _, err := settings.Files.Put(w.Context(), w.st, v, nil); err != nil {
		w.Fatal(err)
	}
}

func (w world) save(name, content string) files.File {
	w.Helper()
	f, err := w.Save(w.Context(), "sarah", name, int64(len(content)), strings.NewReader(content))
	if err != nil {
		w.Fatal(err)
	}
	return f
}

func (w world) tx(f func(ctx context.Context, tx *sqlitedb.Tx) error) error {
	return w.st.Tx(w.Context(), "test", func(tx *sqlitedb.Tx) error { return f(w.Context(), tx) })
}

func (w world) message(id int64, ids ...string) error {
	w.exec(`INSERT OR IGNORE INTO conversations (id, platform, thread_id, private, created_at, updated_at) VALUES ('cnv', 'web', 'x', 1, 1, 1)`)
	w.exec(`INSERT INTO conversation_messages (seq, conversation_id, external_id, author_id, author_name, author_kind, kind, content, sent_at, stored_at) VALUES (?1, 'cnv', 'm' || ?1, '', '', 'human', 'trigger', '', 1, 1)`, id)
	return w.tx(func(ctx context.Context, tx *sqlitedb.Tx) error { return files.ToMessage(ctx, tx, id, "sarah", ids) })
}

// task makes a task with files; closed is how many days ago it was closed, -1:
// it is open.
func (w world) task(id string, closed int, ids ...string) error {
	w.Helper()
	w.exec(`INSERT OR IGNORE INTO spaces (id, upstream_id, slug, name, task_prefix, created_at, updated_at) VALUES ('spc', 'up', 'orbit', 'Orbit', 'ORB', 1, 1)`)
	state, at := "proposed", any(nil)
	if closed >= 0 {
		state, at = "done", time.Now().AddDate(0, 0, -closed).Add(-time.Minute).UnixMilli()
	}
	w.exec(`INSERT INTO tasks (id, space_id, number, task_key, title, type, priority, suggested_priority, state, requester_name, source, created_at, updated_at, closed_at)
		VALUES (?1, 'spc', (SELECT count(*) FROM tasks), ?1, 't', 'bug', 'low', 'low', ?2, 'Sarah', 'web', 1, 1, ?3)`, id, state, at)
	return w.files(id, ids...)
}

func (w world) files(task string, ids ...string) error {
	return w.tx(func(ctx context.Context, tx *sqlitedb.Tx) error { return files.ToTask(ctx, tx, task, "sarah", ids) })
}

// states maps the names of all files to their states.
func (w world) states() map[string]string {
	w.Helper()
	rows, err := w.st.Read().QueryContext(w.Context(), `SELECT name, state, state = 'stored' <> EXISTS (SELECT 1 FROM file_contents WHERE file_id = id) FROM files`)
	out := map[string]string{}
	if _, err := store.Collect(rows, err, func(r *sql.Rows) (_ any, err error) {
		var name, state string
		var wrong bool
		err = r.Scan(&name, &state, &wrong)
		if out[name] = state; wrong {
			w.Errorf("%s is %s, and its content says otherwise", name, state)
		}
		return nil, err
	}); err != nil {
		w.Fatal(err)
	}
	return out
}

func refused(err error) string {
	var r *files.Refused
	if errors.As(err, &r) {
		return r.Reason
	}
	return ""
}

func TestSave(t *testing.T) {
	w := setup(t)
	in, err := os.ReadFile("testdata/camera.jpg")
	if err != nil {
		t.Fatal(err)
	}
	f := w.save("dir/photo.jpg", string(in))
	if f.Name != "photo.jpg" || f.Kind != files.Image || f.MediaType != "image/jpeg" || !f.Checked || f.State != files.Stored || f.Width != 32 || f.CreatedAt.IsZero() {
		t.Errorf("saved %+v", f)
	}
	b, err := w.Content(t.Context(), f.ID)
	sum := sha256.Sum256(b)
	if err != nil || int64(len(b)) != f.Size || hex.EncodeToString(sum[:]) != f.SHA256 || bytes.Contains(b, []byte("TestCam")) {
		t.Errorf("content of %d bytes, %v", len(b), err)
	}
	if b, mediaType, err := w.Preview(t.Context(), f.ID); err != nil || mediaType != "image/jpeg" || int64(len(b)) == f.Size {
		t.Errorf("preview %s, %d bytes, %v", mediaType, len(b), err)
	}
	gif, _ := os.ReadFile("testdata/animated.gif")
	f = w.save("a.gif", string(gif))
	if b, mediaType, err := w.Preview(t.Context(), f.ID); f.Checked || err != nil || mediaType != "image/gif" || !bytes.Equal(b, gif) {
		t.Errorf("a small image is its own preview: %s, %v", mediaType, err)
	}
	f = w.save("tool.exe.png", "MZ\x00\x01\x02")
	if b, err := w.Content(t.Context(), f.ID); f.Kind != files.Other || f.Checked || err != nil || string(b) != "MZ\x00\x01\x02" {
		t.Errorf("a program: %+v, %q, %v", f, b, err)
	}
	if _, _, err := w.Preview(t.Context(), f.ID); err == nil {
		t.Error("a program has a preview")
	}
	f = w.save("empty.txt", "")
	if b, err := w.Content(t.Context(), f.ID); err != nil || len(b) != 0 || f.Size != 0 {
		t.Errorf("an empty file: %q, %v", b, err)
	}
	if f = w.save("env.txt", "KEY=sk-ant-abcdefgh12345678"); f.SecretsRemoved != 1 || !f.Checked {
		t.Errorf("a file with a secret: %+v", f)
	}
}

func TestSizeOfOneFile(t *testing.T) {
	w := setup(t)
	w.limits(func(v *settings.FilesValues) { v.FileMB = 1 })
	big := strings.Repeat("a", 1<<20)
	f := w.save("just.txt", big)
	if _, err := w.Save(t.Context(), "sarah", "over.txt", -1, strings.NewReader(big+"a")); refused(err) != files.ReasonTooLarge || !strings.Contains(err.Error(), "1 MB") {
		t.Errorf("one byte too many: %v", err)
	}
	// A lower limit is for new files.
	w.limits(func(v *settings.FilesValues) { v.TotalMB, v.PersonDailyMB, v.TaskFiles, v.MessageFiles = 1, 1, 1, 1 })
	if b, err := w.Content(t.Context(), f.ID); err != nil || len(b) != 1<<20 {
		t.Errorf("%d bytes, %v", len(b), err)
	}
	for _, c := range []func(*settings.FilesValues){
		func(v *settings.FilesValues) { v.FileMB = settings.MaxFileMB + 1 }, func(v *settings.FilesValues) { v.FileMB = 0 }, func(v *settings.FilesValues) { v.PersonDailyMB = -1 },
	} {
		v, _ := settings.Files.Get(t.Context(), w.st.Read())
		c(&v)
		if _, err := settings.Files.Put(t.Context(), w.st, v, nil); err == nil {
			t.Errorf("%+v was accepted", v)
		}
	}
}

// sender is an upload that waits until it is let go.
type sender struct {
	asked, send chan struct{}
	once        sync.Once
	r           io.Reader
}

func newSender(content string) *sender {
	return &sender{asked: make(chan struct{}), send: make(chan struct{}), r: strings.NewReader(content)}
}

func (s *sender) Read(p []byte) (int, error) {
	s.once.Do(func() { close(s.asked); <-s.send })
	return s.r.Read(p)
}

// Uploads share the memory for what they read: one that does not fit is not
// read before there is room, and stops waiting with its request.
func TestUploadsWaitForMemory(t *testing.T) {
	w := setup(t)
	w.limits(func(v *settings.FilesValues) { v.FileMB, v.PersonDailyMB = settings.MaxFileMB, 0 })
	save := func(ctx context.Context, size int64, r io.Reader) chan error {
		done := make(chan error, 1)
		go func() {
			_, err := w.Save(ctx, "sarah", "x", size, r)
			done <- err
		}()
		return done
	}
	// The largest file there may be takes all the room, and gets through.
	large := newSender("large")
	first := save(t.Context(), settings.MaxFileMB<<20, large)
	<-large.asked
	// An upload of unknown size may be as large, so it waits too.
	for _, size := range []int64{1, -1} {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		r := newSender("s")
		if err := <-save(ctx, size, r); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("size %d: %v", size, err)
		}
		select {
		case <-r.asked:
			t.Errorf("size %d: it was read without room", size)
		default:
		}
		cancel()
	}
	small := save(t.Context(), 1, strings.NewReader("s"))
	close(large.send)
	w.must(<-first)
	w.must(<-small)
}

func TestAnnouncedSize(t *testing.T) {
	w := setup(t)
	if _, err := w.Save(t.Context(), "sarah", "x", 3, strings.NewReader("four")); err == nil {
		t.Error("more than announced was accepted")
	}
	// Too large by what is announced is not read at all.
	if _, err := w.Save(t.Context(), "sarah", "x", 21<<20, iotest.ErrReader(errors.New("read"))); refused(err) != files.ReasonTooLarge {
		t.Errorf("too large: %v", err)
	}
	cut := io.MultiReader(strings.NewReader("half"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := w.Save(t.Context(), "sarah", "x", 8, cut); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("a broken upload: %v", err)
	}
	w.want("nothing of these", nil)
}

// Many uploads at the same time never get past a limit together.
func TestLimitsHoldInParallel(t *testing.T) {
	for reason, limit := range map[string]func(*settings.FilesValues){
		files.ReasonFull:   func(v *settings.FilesValues) { v.TotalMB, v.PersonDailyMB = 1, 0 },
		files.ReasonPerson: func(v *settings.FilesValues) { v.PersonDailyMB = 1 },
	} {
		t.Run(reason, func(t *testing.T) {
			w := setup(t)
			w.limits(limit)
			var wg sync.WaitGroup
			var mu sync.Mutex
			stored, other := 0, 0
			for range 12 {
				b := make([]byte, 300<<10)
				_, _ = rand.Read(b)
				wg.Go(func() {
					_, err := w.Save(t.Context(), "sarah", "x.bin", -1, bytes.NewReader(b))
					mu.Lock()
					defer mu.Unlock()
					switch {
					case err == nil:
						stored++
					case refused(err) == reason:
						other++
					default:
						t.Error(err)
					}
				})
			}
			wg.Wait()
			if stored != 3 || other != 9 {
				t.Errorf("%d stored and %d refused, want 3 and 9", stored, other)
			}
			_, err := w.Save(t.Context(), "max", "y.bin", -1, bytes.NewReader(make([]byte, 300<<10)))
			if want := map[string]string{files.ReasonFull: files.ReasonFull}[reason]; refused(err) != want {
				t.Errorf("somebody else: %v", err)
			}
			// A day later there is room for the person again.
			if w.exec(`UPDATE files SET created_at = created_at - 86400000`); reason == files.ReasonPerson {
				w.save("z.bin", strings.Repeat("a", 300<<10))
			}
		})
	}
}

func TestAttach(t *testing.T) {
	w := setup(t)
	w.limits(func(v *settings.FilesValues) { v.MessageFiles, v.TaskFiles = 2, 3 })
	a, b, c, d := w.save("a", "a").ID, w.save("b", "b").ID, w.save("c", "c").ID, w.save("d", "d").ID
	theirs, err := w.Save(t.Context(), "max", "x", -1, strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	for i, ids := range [][]string{{a, b, c}, {theirs.ID}, {"fil_none"}, {a, a}} {
		if err := w.message(int64(i+1), ids...); err == nil {
			t.Errorf("message %d with %v was accepted", i, ids)
		}
	}
	if err := w.message(10, b, a); err != nil {
		t.Fatal(err)
	}
	if err := w.message(11, a); err == nil {
		t.Error("an upload was used for a second message")
	}
	if err := w.task("t1", -1, a, c, d); err != nil {
		t.Fatal(err)
	}
	if err := w.files("t1", a, c, d, b); err == nil {
		t.Error("a fourth file was accepted")
	}
	if err := w.files("t1", a, a); err == nil {
		t.Error("a file was accepted twice")
	}
	// With a lower limit the task keeps what it has, and can lose some.
	w.limits(func(v *settings.FilesValues) { v.TaskFiles = 1 })
	if err := w.files("t1", d, c, a); err != nil {
		t.Errorf("another order: %v", err)
	}
	if err := w.files("t1", c, a); err != nil {
		t.Errorf("one less: %v", err)
	}
	rows, err := w.st.Read().QueryContext(t.Context(), `SELECT file_id FROM task_files WHERE task_id = 't1' ORDER BY position`)
	got, err := store.Collect(rows, err, func(r *sql.Rows) (s string, err error) { err = r.Scan(&s); return s, err })
	if err != nil || !slices.Equal(got, []string{c, a}) {
		t.Errorf("files of the task: %v %v", got, err)
	}
}

func (w world) must(err error) {
	w.Helper()
	if err != nil {
		w.Fatal(err)
	}
}

func (w world) want(step string, want map[string]string) {
	w.Helper()
	got := w.states()
	for name, state := range want {
		if got[name] != state {
			w.Errorf("%s: %s is %q, want %q", step, name, got[name], state)
		}
	}
	for name, state := range got {
		if _, ok := want[name]; !ok {
			w.Errorf("%s: %s is still there, %s", step, name, state)
		}
	}
}

func TestSweepAndRetention(t *testing.T) {
	w := setup(t)
	id := map[string]string{}
	for _, n := range []string{"unused", "forgotten", "said", "taken out", "open", "closed", "just closed", "closed and said", "closed and open", "closed and sending", "closed and sent"} {
		id[n] = w.save(n, n).ID
	}
	w.must(w.message(1, id["said"], id["closed and said"]))
	w.must(w.task("open", -1, id["taken out"], id["open"], id["closed and open"]))
	w.must(w.files("open", id["open"], id["closed and open"]))
	w.must(w.task("closed", 91, id["closed"], id["closed and said"], id["closed and open"], id["closed and sending"], id["closed and sent"]))
	w.must(w.task("just closed", 89, id["just closed"]))
	w.exec(`INSERT INTO task_reviews (id, task_id, revision, decision, reviewer_id, reviewer_name, space_id, priority, correlation_id, created_at) VALUES ('r', 'closed', 1, 'approved', '', '', 'spc', 'low', '', 1)`)
	for i, state := range []string{"retrying", "delivered"} {
		w.exec(`INSERT INTO deliveries (id, task_id, revision, review_id, connection, upstream_space, correlation_id, title, body, urgency, state, next_attempt_at, created_at, updated_at)
			VALUES (?1, 'closed', ?2, 'r', '', '', ?1, '', '', '', ?1, 1, 1, 1)`, state, i)
		w.exec(`INSERT INTO delivery_files (delivery_id, file_id, position, upload_key) VALUES (?, ?, 0, ?)`, state, id[map[string]string{"retrying": "closed and sending", "delivered": "closed and sent"}[state]], state)
	}
	w.exec(`UPDATE files SET expires_at = 1 WHERE name = 'forgotten'`)

	w.must(w.Retain(t.Context(), 0))
	want := map[string]string{}
	for n := range id {
		want[n] = files.Stored
	}
	delete(want, "forgotten")
	delete(want, "taken out")
	w.want("kept forever", want)

	w.must(w.Retain(t.Context(), 90))
	want["closed"], want["closed and sent"] = files.Removed, files.Removed
	w.want("after 90 days", want)

	// The administrator removes more, but nothing that is still needed.
	due, err := w.Module().Storage[0].Due(t.Context(), time.Now().Add(time.Minute))
	w.must(err)
	done, err := w.Module().Storage[0].Clean(t.Context(), time.Now().Add(time.Minute))
	w.must(err)
	if done != due || done.Count != 3 || done.Bytes != int64(len("said")+len("just closed")+len("closed and said")) {
		t.Errorf("cleaned %+v, announced %+v", done, due)
	}
	want["said"], want["just closed"], want["closed and said"] = files.Removed, files.Removed, files.Removed
	w.want("cleaned up", want)
	if _, err := w.Content(t.Context(), id["said"]); err == nil {
		t.Error("a removed file has content")
	}

	// The conversation goes, and what a task uses stays.
	w.must(w.tx(func(ctx context.Context, tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM conversations`); err != nil {
			return err
		}
		return files.Sweep(ctx, tx)
	}))
	delete(want, "said")
	w.want("without the conversation", want)
	u, err := w.Module().Storage[0].Usage(t.Context())
	if err != nil || u.Count != 4 || u.OldestAt.IsZero() {
		t.Errorf("usage %+v, %v", u, err)
	}
}

// More than fits into one step.
func TestSweepMany(t *testing.T) {
	w := setup(t)
	for range 45 {
		w.save("x", "x")
	}
	w.exec(`UPDATE files SET expires_at = 1`)
	w.must(w.Retain(t.Context(), 0))
	w.want("all are swept", nil)
}

// The database refuses to delete a file that is in use, and the sweep knows
// every table that uses files. Add a new one to the list references.
func TestReferences(t *testing.T) {
	w := setup(t)
	id := w.save("x", "x").ID
	w.must(w.task("t", -1, id))
	if _, err := w.st.Write().ExecContext(t.Context(), `DELETE FROM files`); err == nil {
		t.Error("a file of a task could be deleted")
	}
	rows, err := w.st.Read().QueryContext(t.Context(), `SELECT m.name FROM sqlite_master m, pragma_foreign_key_list(m.name) f WHERE m.type = 'table' AND f."table" = 'files' AND m.name <> 'file_contents' ORDER BY m.name`)
	got, err := store.Collect(rows, err, func(r *sql.Rows) (s string, err error) { err = r.Scan(&s); return s, err })
	if want := slices.Sorted(slices.Values(files.References)); err != nil || !slices.Equal(got, want) {
		t.Errorf("tables %v, the sweep knows %v, %v", got, want, err)
	}
}

func TestBackupHoldsFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spacemate.db")
	kw, err := keyring.NewLocalWrapper(keyring.GenerateKEK())
	if err != nil {
		t.Fatal(err)
	}
	open := func(path string) *store.Store {
		st, err := store.Open(t.Context(), path, kw, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	content := make([]byte, 3<<20)
	_, _ = rand.Read(content)
	f, err := files.New(open(path), t.TempDir()).Save(t.Context(), "sarah", "x.bin", -1, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Backup(t.Context(), path, t.TempDir(), 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := world{t, nil, files.New(open(backup), t.TempDir())}.Content(t.Context(), f.ID)
	if err != nil || !bytes.Equal(got, content) {
		t.Errorf("the backup has %d bytes, want %d, %v", len(got), len(content), err)
	}
}

// read returns what Open gives.
func (w world) read(ctx context.Context, id string, preview bool) ([]byte, string, error) {
	f, mediaType, err := w.Open(ctx, id, preview)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	return b, mediaType, err
}

func (w world) Content(ctx context.Context, id string) ([]byte, error) {
	b, _, err := w.read(ctx, id, false)
	return b, err
}

func (w world) Preview(ctx context.Context, id string) ([]byte, string, error) {
	return w.read(ctx, id, true)
}
