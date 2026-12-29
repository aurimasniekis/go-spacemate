package files_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/settings"
)

// phone takes a response slowly, but never stops taking it.
type phone struct {
	*httptest.ResponseRecorder
	pause time.Duration
}

func (p phone) Write(b []byte) (int, error) {
	time.Sleep(p.pause)
	return p.ResponseRecorder.Write(b)
}

// A download holds room on the disk, so it has an end however steadily it
// trickles, one that a slow phone meets for the largest file.
func TestSlowDownload(t *testing.T) {
	t.Parallel()
	w := setup(t)
	largest := int64(settings.MaxFileMB) << 20
	if took := w.DownloadTime()(largest); took < time.Duration(largest/(32<<10))*time.Second {
		t.Errorf("the largest file has %v", took)
	}
	f := w.save("large.bin", string(make([]byte, 2<<20)))
	w.SetDownloadTime(func(int64) time.Duration { return 100 * time.Millisecond })
	// 64 pieces of 32 KB: more than a second in all.
	res := phone{httptest.NewRecorder(), 20 * time.Millisecond}
	w.Serve(res, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), "sarah", f, false)
	if n := res.Body.Len(); res.Code != http.StatusOK || n == 0 || n >= int(f.Size) {
		t.Errorf("%d, %d of %d bytes", res.Code, n, f.Size)
	}
}

func TestFileTwiceInAMessage(t *testing.T) {
	t.Parallel()
	w := setup(t)
	a := w.save("a.txt", "a")
	if err := w.message(1, a.ID, a.ID); err == nil || err.Error() != "a file is there twice" {
		t.Errorf("twice: %v", err)
	}
}
