package spacemantest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

// Handed is a file handed over for the requester of a task, as SpaceMan 0.1.35
// and later lists it.
type Handed struct {
	AttachmentID string    `json:"attachment_id"`
	TaskID       string    `json:"task_id"`
	Name         string    `json:"name"`
	Size         int64     `json:"size"`
	Mime         string    `json:"mime"`
	SHA256       string    `json:"sha256"`
	Caption      string    `json:"caption,omitempty"`
	HandedOverAt time.Time `json:"handed_over_at"`
	content      []byte
}

type handOvers struct {
	handed    []*Handed
	takenBack []TakenBack
	version   string
	noFiled   bool
	downloads int
	// downloading runs during each download.
	downloading func()
	alter       func(map[string]any) any
}

func newHandOvers() handOvers { return handOvers{version: "0.1.35"} }

// Hand hands a file over for the task that Triage linked to an item, and
// returns its ID.
func (f *Fake) Hand(correlation, name, content, caption string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, i := range f.items {
		if i.CorrelationID != correlation || i.LinkedID == "" {
			continue
		}
		sum := sha256.Sum256([]byte(content))
		h := &Handed{AttachmentID: must("att"), TaskID: i.LinkedID, Name: name, Size: int64(len(content)), Mime: "application/octet-stream",
			SHA256: hex.EncodeToString(sum[:]), Caption: caption, HandedOverAt: time.Now().UTC(), content: []byte(content)}
		f.handed = append(f.handed, h)
		return h.AttachmentID
	}
	panic("no item with a task: " + correlation)
}

// TakeBack ends a hand-over. From SpaceMan 0.1.36 the item lists it.
func (f *Fake) TakeBack(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handed = slices.DeleteFunc(f.handed, func(h *Handed) bool {
		if h.AttachmentID != id {
			return false
		}
		f.takenBack = append(f.takenBack, TakenBack{AttachmentID: id, TaskID: h.TaskID, TakenBackAt: time.Now().UTC()})
		return true
	})
}

// TakenBack is an entry of the list of what was taken back.
type TakenBack struct {
	AttachmentID string    `json:"attachment_id"`
	TaskID       string    `json:"task_id"`
	TakenBackAt  time.Time `json:"taken_back_at"`
}

// says fills in the two lists of an item, as its version does.
func (f *Fake) says(item *Item) {
	if f.version < "0.1.36" {
		if list := f.listed(item.LinkedID); len(list) > 0 {
			item.RequesterFiles = list
		}
		return
	}
	gone := []TakenBack{}
	for _, t := range f.takenBack {
		if t.TaskID == item.LinkedID {
			gone = append(gone, t)
		}
	}
	item.RequesterFiles, item.TakenBack = append([]*Handed{}, f.listed(item.LinkedID)...), gone
}

// Tamper changes the content behind an ID, and not what is said of it.
func (f *Fake) Tamper(id, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range f.handed {
		if h.AttachmentID == id {
			h.content = []byte(content)
		}
	}
}

// Alter changes what it answers for one inbox item: change gets the answer as
// JSON values and returns what is sent instead, or nil for an error. A nil
// change ends it.
func (f *Fake) Alter(change func(item map[string]any) any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.alter = change
}

// GrantFiled gives the inbox token the permission attachment:read_own, or takes
// it.
func (f *Fake) GrantFiled(may bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noFiled = !may
}

// SetVersion makes it that version; before 0.1.35 nothing is handed over, and
// after it the item also lists what was taken back.
func (f *Fake) SetVersion(v string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.version = v
}

// OnDownload runs `during` while a download is being answered. It must not call
// the fake. Nil ends it.
func (f *Fake) OnDownload(during func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.downloading = during
}

// Downloads is how many downloads were asked for.
func (f *Fake) Downloads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.downloads
}

// answerItem answers with one item. The caller holds the lock.
func (f *Fake) answerItem(w http.ResponseWriter, item Item) {
	if f.alter == nil {
		answer(w, 200, item)
		return
	}
	var values map[string]any
	raw, err := json.Marshal(item)
	if err == nil {
		err = json.Unmarshal(raw, &values)
	}
	if err != nil {
		panic(err)
	}
	if out := f.alter(values); out != nil {
		answer(w, 200, out)
		return
	}
	problem(w, 500, "internal", "something broke")
}

// listed returns what is handed over for a task. The caller holds the lock.
func (f *Fake) listed(task string) []*Handed {
	if f.version == "0.1.34" {
		return nil
	}
	var out []*Handed
	for _, h := range f.handed {
		if task != "" && h.TaskID == task {
			out = append(out, h)
		}
	}
	return out
}

func (f *Fake) handleHandOvers(mux *http.ServeMux, p string, guard func(func(http.ResponseWriter, *http.Request)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v1/system/info", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		answer(w, 200, map[string]any{"version": f.version})
	})
	mux.HandleFunc("GET "+p+"/{space}/attachments/{id}/content", guard(func(w http.ResponseWriter, r *http.Request) {
		f.downloads++
		if f.downloading != nil {
			f.downloading()
		}
		// To a token that may not, there is nothing.
		if f.noFiled {
			problem(w, 404, "not_found", "run not found")
			return
		}
		for _, h := range f.handed {
			// Only what was handed over for an item of the same token.
			if h.AttachmentID == r.PathValue("id") && slices.ContainsFunc(f.items, func(i *Item) bool {
				return i.LinkedID == h.TaskID && i.SpaceID == r.PathValue("space") && i.token == bearer(r)
			}) {
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(h.content)
				return
			}
		}
		problem(w, 404, "not_found", "attachment not found")
	}))
}
