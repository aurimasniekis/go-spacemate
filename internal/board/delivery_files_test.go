package board_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

//nolint:gochecknoglobals // read-only
var sent = map[string]string{"photo.bin": "\x00\x01the picture", "notes.txt": "the notes"}

// approvedWith approves a task with the files of sent.
func approvedWith(t *testing.T) *world {
	w := setup(t)
	w.approveFiles()
	return w
}

func (w *world) approveFiles() {
	w.t.Helper()
	task := w.proposeWith(w.admin, "Something", w.admin.Upload("photo.bin", []byte(sent["photo.bin"])), w.admin.Upload("notes.txt", []byte(sent["notes.txt"])))
	w.admin.Want(200, "POST", "/api/v1/tasks/"+task.Key+"/approval", approval(task), nil)
}

// arrived checks that there is one item, with all files or with none.
func (w *world) arrived(withFiles bool) {
	w.t.Helper()
	w.delivery("delivered", false, 1)
	got, want := map[string]string{}, map[string]string{}
	for _, a := range w.up.Items()[0].Attachments {
		got[a.Name] = a.SHA256
	}
	for name, content := range sent {
		if sum := sha256.Sum256([]byte(content)); withFiles {
			want[name] = hex.EncodeToString(sum[:])
		}
	}
	if len(got) != len(want) || got["photo.bin"] != want["photo.bin"] || got["notes.txt"] != want["notes.txt"] {
		w.t.Errorf("SpaceMan has the files %v, want %v", got, want)
	}
}

func (w *world) steps(n int) {
	w.t.Helper()
	for range n {
		w.due("0")
		w.step()
	}
}

func (w *world) resolve(status int, action string) {
	w.t.Helper()
	w.admin.Want(status, "POST", "/api/v1/tasks/ORB-1/delivery", map[string]string{"action": action}, nil)
}

func (w *world) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := w.Store.Write().ExecContext(w.t.Context(), query, args...); err != nil {
		w.t.Fatal(err)
	}
}

func TestDeliveryWithFiles(t *testing.T) {
	w := setup(t)
	plain := w.propose(w.admin, "Without files")
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/approval", approval(plain), nil)
	w.step()
	if it := w.up.Items(); len(it) != 1 || strings.Contains(it[0].Body, "Files") || it[0].AttachmentIDs != nil {
		t.Fatalf("a task without files sent %+v", it)
	}
	if tried, _ := w.up.Uploads(); tried != 0 {
		t.Error("something was uploaded for a task without files")
	}
	w.approveFiles()
	w.step()
	d := w.get(w.admin, "ORB-2")
	if d.Submitted.State != "pending" || len(d.Submitted.Files) != 2 || !d.Submitted.Files[0].Uploaded || d.Submitted.Files[1].Uploaded || len(w.up.Items()) != 1 {
		t.Fatalf("after one upload: %+v", d.Submitted)
	}
	w.step()
	w.step()
	items := w.up.Items()
	if len(items) != 2 || len(items[1].Attachments) != 2 || items[1].Attachments[0].Name != "photo.bin" || items[1].Attachments[1].Name != "notes.txt" {
		t.Fatalf("SpaceMan got %+v", items)
	}
	for _, want := range []string{"## Files\n\n- `photo.bin` (13 bytes)\n- `notes.txt` (9 bytes)\n", "information, not a request", "- SpaceMate: [ORB-2]"} {
		if !strings.Contains(items[1].Body, want) {
			t.Errorf("the text lacks %q:\n%s", want, items[1].Body)
		}
	}
	if w.get(w.admin, "ORB-2").State != "in_spaceman" {
		t.Error("the task did not move on")
	}
}

// Wherever it stops, by a lost connection or because the server is killed,
// SpaceMan gets one item with all files in the end.
func TestDeliveryStopsAnywhere(t *testing.T) {
	type point struct {
		name string
		at   int  // which upload; 0: the item
		read bool // SpaceMan has it already
	}
	points := []point{{"before the first upload", 1, false}, {"after the first upload", 1, true}, {"before the second upload", 2, false}, {"after the second upload", 2, true}, {"before the item", 0, false}, {"after the item", 0, true}}
	for _, p := range points {
		for _, killed := range []bool{false, true} {
			name := p.name + ", connection lost"
			if killed {
				name = p.name + ", killed"
			}
			t.Run(name, func(t *testing.T) {
				w := approvedWith(t)
				var restore func()
				var reached atomic.Bool
				stop := func() bool {
					if killed {
						restore = w.snapshot()
					}
					reached.Store(true) // after restore, which the test reads then
					panic(http.ErrAbortHandler)
				}
				w.up.UploadFault(func(_ http.ResponseWriter, r *http.Request, before bool) bool {
					if tried := w.tried(); tried+1 == p.at && !reached.Load() && before != p.read {
						if before { // in the middle of the file
							_, _ = r.Body.Read(make([]byte, 100))
						}
						return stop()
					}
					return false
				})
				w.up.Fault(func(_ http.ResponseWriter, before bool) bool {
					if p.at == 0 && !reached.Load() && before != p.read {
						return stop()
					}
					return false
				})
				for range 3 {
					if !reached.Load() {
						w.step()
					}
				}
				if !reached.Load() {
					t.Fatal("it did not stop")
				}
				if killed {
					restore()
				}
				w.Restart()
				w.admin = w.Admin()
				w.Work()
				apptest.Eventually(t, "delivery", func() bool {
					w.due("0")
					w.Board.Wake()
					return w.get(w.admin, "ORB-1").State == "in_spaceman"
				})
				w.arrived(true)
			})
		}
	}
}

// tried is how many files are uploaded as far as SpaceMate knows.
func (w *world) tried() (n int) {
	if err := w.Store.Read().QueryRow(`SELECT count(*) FROM delivery_files WHERE attachment_id <> ''`).Scan(&n); err != nil {
		w.t.Error(err)
	}
	return n
}

// snapshot remembers the delivery as it is on the disk now. A killed server
// stores nothing after it.
func (w *world) snapshot() (restore func()) {
	var state string
	var attempts int
	var first sql.NullInt64
	if err := w.Store.Read().QueryRow(`SELECT state, attempts, first_attempt_at FROM deliveries`).Scan(&state, &attempts, &first); err != nil {
		w.t.Error(err)
	}
	n := w.tried()
	return func() {
		w.exec(`UPDATE deliveries SET state = ?, attempts = ?, first_attempt_at = ?, last_error = '', inbox_item_id = '', delivered_at = NULL, next_attempt_at = 0`, state, attempts, first)
		w.exec(`UPDATE delivery_files SET attachment_id = '', uploaded_at = NULL WHERE position >= ?`, n)
		w.exec(`UPDATE tasks SET state = 'accepted'`)
	}
}

// The table of decision 7: what SpaceMan answers to a file, and what becomes of
// the task.
func TestDeliveryOfFilesRefused(t *testing.T) {
	answer := func(status int, header http.Header, body string) func(http.ResponseWriter, *http.Request, bool) bool {
		return func(w http.ResponseWriter, _ *http.Request, _ bool) bool {
			for k, v := range header {
				w.Header()[k] = v
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return true
		}
	}
	for _, c := range []struct {
		name    string
		status  int
		code    string
		state   string
		says    []string
		minWait string
	}{
		{"missing permission", 404, "not_found", "retrying", []string{"attachment:write", "not there any more"}, ""},
		{"missing permission, with a wide token", 403, "forbidden", "retrying", []string{"attachment:write"}, ""},
		{"wrong token", 401, "unauthorized", "retrying", []string{"401"}, ""},
		{"busy", 503, "unavailable", "retrying", []string{"503"}, ""},
		{"too many requests", 429, "rate_limited", "retrying", []string{"429"}, "600000"},
		{"file refused", 422, "validation_failed", "failed", []string{"“photo.bin” (13 bytes)", "the words of SpaceMan"}, ""},
		{"quota full", 409, "precondition_failed", "failed", []string{"“photo.bin”", "the words of SpaceMan"}, ""},
		{"older SpaceMan", 404, "", "failed", []string{"does not take files"}, ""},
		{"unknown answer", 418, "teapot", "failed", []string{"“photo.bin”"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := approvedWith(t)
			header := http.Header{}
			if c.minWait != "" {
				header.Set("Retry-After", "700")
			}
			w.up.UploadFault(answer(c.status, header, `{"code":"`+c.code+`","detail":"the words of SpaceMan"}`))
			w.step()
			w.delivery(c.state, false, 0)
			d := w.get(w.admin, "ORB-1").Submitted
			for _, want := range c.says {
				if !strings.Contains(d.LastError, want) {
					t.Errorf("the reviewer reads %q, without %q", d.LastError, want)
				}
			}
			if c.minWait != "" {
				var ok bool
				if err := w.Store.Read().QueryRow(`SELECT next_attempt_at - updated_at >= ? FROM deliveries`, 600000).Scan(&ok); err != nil || !ok {
					t.Errorf("SpaceMan asked for more time, %v", err)
				}
			}
			w.up.UploadFault(nil)
			if c.state == "failed" {
				w.steps(1)
				w.delivery("failed", false, 0) // not by itself
				w.resolve(200, "retry")
			}
			w.steps(3)
			w.arrived(true)
		})
	}
}

func TestDeliveryWaitsForPermission(t *testing.T) {
	w := approvedWith(t)
	w.up.Grant(false)
	w.steps(15)
	w.delivery("retrying", false, 0)
	var wait int
	if err := w.Store.Read().QueryRow(`SELECT next_attempt_at - updated_at FROM deliveries`).Scan(&wait); err != nil || wait > 600_000 {
		t.Errorf("waits %d ms, %v", wait, err)
	}
	w.up.Grant(true)
	w.steps(3) // nobody clicked
	w.arrived(true)
}

func TestDeliveryOfFilesUnreachable(t *testing.T) {
	w := approvedWith(t)
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": "http://127.0.0.1:1"}, nil)
	w.steps(2)
	w.delivery("retrying", false, 0)
	w.connect(spacemantest.InboxToken)
	w.steps(3)
	w.arrived(true)
}

func (w *world) largest(mb int) {
	w.t.Helper()
	url, _ := upstream.Load(w.t)
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": url, "max_file_mb": mb}, nil)
}

func TestDeliveryOfLargeFile(t *testing.T) {
	w := setup(t)
	task := w.proposeWith(w.admin, "Something", w.admin.Upload("large.bin", make([]byte, 1<<20+1)))
	w.largest(1)
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/approval", approval(task), nil)
	w.step()
	w.delivery("failed", false, 0)
	if d := w.get(w.admin, "ORB-1").Submitted; !strings.Contains(d.LastError, "“large.bin” (1.0 MB) is larger than SpaceMan takes, 1 MB") {
		t.Errorf("the reviewer reads %q", d.LastError)
	}
	if tried, _ := w.up.Uploads(); tried != 0 {
		t.Error("it was sent all the same")
	}
	w.largest(25)
	w.resolve(200, "retry")
	w.steps(2)
	w.delivery("delivered", false, 1)
}

func TestDeliveryWithoutFiles(t *testing.T) {
	for _, state := range []string{"failed", "retrying"} {
		t.Run(state, func(t *testing.T) {
			w := approvedWith(t)
			w.resolve(409, "without_files") // nothing went wrong
			w.up.UploadFault(func(rw http.ResponseWriter, _ *http.Request, _ bool) bool {
				rw.WriteHeader(map[string]int{"failed": 422, "retrying": 503}[state])
				return true
			})
			w.step()
			w.delivery(state, false, 0)
			w.WithToken(w.admin.Token("*:*")).Want(403, "POST", "/api/v1/tasks/ORB-1/delivery", map[string]string{"action": "without_files"}, nil)
			w.resolve(200, "without_files")
			w.steps(1)
			w.arrived(false)
			if b := w.up.Items()[0].Body; !strings.Contains(b, "they were not sent") || !strings.Contains(b, "`photo.bin`") || !strings.Contains(b, "`notes.txt`") {
				t.Errorf("the text does not name what is missing:\n%s", b)
			}
			d := w.get(w.admin, "ORB-1")
			if len(d.Files) != 2 || !slices.ContainsFunc(d.History, func(e board.Entry) bool { return strings.Contains(e.Body, "without its files") }) {
				t.Errorf("history %+v", d.History)
			}
			if _, log := text(t, w.admin, "/audit-events?target_id="+d.ID); !strings.Contains(log, "files_left_out") || strings.Contains(log, "photo.bin") {
				t.Errorf("audit log: %s", log)
			}
		})
	}
	t.Run("uncertain", func(t *testing.T) {
		w := approvedWith(t)
		w.steps(2)
		w.up.Fault(func(rw http.ResponseWriter, before bool) bool {
			if !before {
				rw.WriteHeader(http.StatusBadGateway)
			}
			return !before
		})
		w.steps(1)
		w.delivery("uncertain", false, 1)
		w.resolve(409, "without_files")
		w.exec(`UPDATE deliveries SET needs_admin = 1`)
		w.resolve(409, "without_files")
		w.resolve(200, "retry")
		w.steps(1)
		w.arrived(true)
	})
}

// What a full quota refused is tried again without uploading the others a
// second time: they count against the same quota.
func TestDeliveryKeepsUploadsOnRetry(t *testing.T) {
	w := approvedWith(t)
	w.step()
	w.up.UploadFault(func(rw http.ResponseWriter, _ *http.Request, _ bool) bool {
		rw.WriteHeader(http.StatusConflict)
		return true
	})
	w.step()
	w.delivery("failed", false, 0)
	w.up.UploadFault(nil)
	before, _ := w.up.Uploads()
	w.resolve(200, "retry")
	w.steps(2)
	w.arrived(true)
	if tried, _ := w.up.Uploads(); tried != before+1 {
		t.Errorf("uploaded %d more files, want 1", tried-before)
	}
}

// A refusal of the item that stays is not answered with uploads for ever.
func TestDeliveryRenewsOnce(t *testing.T) {
	w := approvedWith(t)
	var items atomic.Int32
	w.up.Fault(func(rw http.ResponseWriter, before bool) bool {
		if before {
			items.Add(1)
			rw.WriteHeader(http.StatusUnprocessableEntity)
		}
		return before
	})
	for range 30 {
		w.exec(`UPDATE delivery_files SET uploaded_at = uploaded_at - 11 * 60000`) // the uploads take long
		w.steps(1)
	}
	w.delivery("failed", false, 0)
	if tried, _ := w.up.Uploads(); tried != 4 || items.Load() != 2 {
		t.Errorf("%d uploads and %d requests for the item", tried, items.Load())
	}
}

// A decision taken while a file is on its way is not undone by what became of
// that upload.
func TestDeliveryDecidedDuringUpload(t *testing.T) {
	for _, status := range []int{http.StatusUnprocessableEntity, 0} {
		name := "the upload is refused"
		if status == 0 {
			name = "the upload works"
		}
		t.Run(name, func(t *testing.T) {
			w := approvedWith(t)
			w.up.UploadFault(func(rw http.ResponseWriter, _ *http.Request, _ bool) bool {
				rw.WriteHeader(http.StatusServiceUnavailable)
				return true
			})
			w.step()
			w.delivery("retrying", false, 0)
			var once atomic.Bool
			var clicked atomic.Int32
			w.up.UploadFault(func(rw http.ResponseWriter, _ *http.Request, before bool) bool {
				if before && once.CompareAndSwap(false, true) {
					res := w.admin.Do(t.Context(), "POST", "/api/v1/tasks/ORB-1/delivery", map[string]string{"action": "without_files"}, nil)
					_ = res.Body.Close()
					clicked.Store(int32(res.StatusCode))
					if status != 0 {
						rw.WriteHeader(status)
						return true
					}
				}
				return false
			})
			w.steps(1)
			if clicked.Load() != 200 {
				t.Fatalf("the click was answered %d", clicked.Load())
			}
			if d := w.get(w.admin, "ORB-1"); d.Submitted.State != "pending" {
				t.Fatalf("after the upload: %+v", d.Submitted)
			}
			w.steps(1)
			w.arrived(false)
		})
	}
}

// Uploads that nothing used are gone after a day.
func TestDeliveryOfOldUploads(t *testing.T) {
	old := func(w *world) { w.exec(`UPDATE delivery_files SET uploaded_at = uploaded_at - 21 * 3600000`) }
	lost := func(w *world, arrives bool) {
		w.up.Fault(func(rw http.ResponseWriter, before bool) bool {
			if before == arrives {
				return false
			}
			rw.WriteHeader(http.StatusBadGateway)
			return true
		})
		w.steps(1)
		w.up.Fault(nil)
	}
	t.Run("the item was never sent", func(t *testing.T) {
		w := approvedWith(t)
		w.steps(2)
		old(w)
		w.up.Forget()
		w.steps(4)
		w.arrived(true)
	})
	t.Run("the item never arrived", func(t *testing.T) {
		w := approvedWith(t)
		w.steps(2)
		lost(w, false)
		w.delivery("uncertain", false, 0)
		old(w)
		w.due("21 * 3600000")
		w.up.Forget()
		w.steps(4)
		w.arrived(true)
	})
	t.Run("the item arrived", func(t *testing.T) {
		w := approvedWith(t)
		w.steps(2)
		lost(w, true)
		old(w)
		w.due("21 * 3600000")
		w.steps(1)
		w.arrived(true)
		if tried, _ := w.up.Uploads(); tried != 2 {
			t.Errorf("uploaded %d times", tried)
		}
	})
	// The list does not show the item yet, so the files are uploaded again. The
	// key of the item holds a second one back.
	t.Run("the item arrived and is not in the list", func(t *testing.T) {
		w := approvedWith(t)
		w.steps(2)
		lost(w, true)
		old(w)
		w.up.Hide(true)
		w.steps(4)
		w.delivery("uncertain", false, 1)
		if tried, _ := w.up.Uploads(); tried != 4 {
			t.Errorf("uploaded %d times", tried)
		}
		w.up.Hide(false)
		w.steps(1)
		w.arrived(true)
	})
	t.Run("too late to send again", func(t *testing.T) {
		w := approvedWith(t)
		w.steps(2)
		lost(w, false)
		old(w)
		w.up.Forget()
		w.due("25 * 3600000")
		w.step()
		w.delivery("uncertain", true, 0)
		w.resolve(200, "send_again")
		w.steps(4)
		w.arrived(true)
	})
	t.Run("gone early", func(t *testing.T) {
		w := approvedWith(t)
		w.steps(2)
		w.exec(`UPDATE delivery_files SET uploaded_at = uploaded_at - 3600000`)
		w.up.Forget()
		w.steps(4)
		w.arrived(true)
	})
	t.Run("gone at once", func(t *testing.T) {
		w := approvedWith(t)
		w.steps(2)
		w.up.Forget()
		w.steps(4)
		w.delivery("failed", false, 0) // not for ever
		w.resolve(200, "retry")
		w.steps(3)
		w.arrived(true)
	})
	t.Run("made with another token", func(t *testing.T) {
		w := approvedWith(t)
		w.steps(1)
		w.connect(spacemantest.InboxToken + "2")
		w.steps(4)
		w.arrived(true)
	})
}
