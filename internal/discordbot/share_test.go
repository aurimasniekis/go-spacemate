package discordbot_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
)

func finished(t *testing.T, list ...apptest.Given) (w *world, thread string, d board.Detail) {
	t.Helper()
	w = setup(t)
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Repair the export", "") })
	m := w.discord.Tell(dev, by(sarah, at+"repair the export"))
	w.sent(1)
	return w, m.ID, w.Finish(w.admin, w.up, w.tasks()[0], list...)
}

// shared are the contents of what was posted for releases, with "text+" for
// the text.
func (w *world) shared() (out []string) {
	for _, s := range w.discord.Sent()[1:] {
		what := strings.Join(s.Files, " ")
		if strings.Contains(s.Content, "What came of") {
			what = "text+" + what
		}
		out = append(out, what)
	}
	return out
}

func two() []apptest.Given {
	return []apptest.Given{{Name: "a.txt", Content: "first"}, {Name: "b.txt", Content: "second"}}
}

func TestReleaseFiles(t *testing.T) {
	t.Parallel()
	w, thread, d := finished(t, two()...)
	w.Release(w.admin, 200, d.ID, "See the files.", 0, d.Handed)
	if _, s := w.Settled(w.admin, d.ID); s != "posted: posted posted" {
		t.Errorf("it is %s", s)
	}
	if got := w.shared(); !slices.Equal(got, []string{"text+first second"}) {
		t.Fatalf("posted %q", got)
	}
	p := w.discord.Sent()[1]
	if p.Channel != thread || p.Nonce == "" || !p.Enforce || !strings.HasPrefix(p.Content, "<@"+sarah.ID+">") || !slices.Equal(p.Mentions.Users, []string{sarah.ID}) || p.Attachments[1].Name != "b.txt" {
		t.Errorf("posted %+v", p)
	}
	// A long text is first, and the files mention nobody.
	w.Release(w.admin, 200, d.ID, strings.Repeat("It works. ", 300), 1, d.Handed)
	if _, s := w.Settled(w.admin, d.ID); s != "posted: posted posted" {
		t.Errorf("the long one is %s", s)
	}
	list := w.discord.Sent()
	if last := list[len(list)-1]; last.Content != "" || len(last.Files) != 2 || len(last.Mentions.Users) != 0 {
		t.Errorf("posted %+v", last)
	}
}

// Discord posts nothing twice within minutes, but SpaceMate does not rely on
// that: what is unclear is for a reviewer.
func TestReleaseFilesAnswerLost(t *testing.T) {
	t.Parallel()
	w, _, d := finished(t, two()...)
	w.discord.Lose("POST /messages")
	w.Release(w.admin, 200, d.ID, "See the files.", 0, d.Handed)
	r, s := w.Settled(w.admin, d.ID)
	if s != "unclear: unclear unclear" || len(w.shared()) != 1 {
		t.Errorf("it is %s, posted %q", s, w.shared())
	}
	// Posted again although it is there, it is not there twice.
	w.Decide(w.admin, 200, d.ID, r.ID, "post_again")
	if _, s := w.Settled(w.admin, d.ID); s != "posted: posted posted" || len(w.shared()) != 1 {
		t.Errorf("posted again it is %s, %q", s, w.shared())
	}
}

func TestReleaseFilesRefused(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name         string
		status, code int
		why          string
	}{
		{"no permission", http.StatusForbidden, discord.NoPermission, "Attach Files"},
		{"too large", http.StatusRequestEntityTooLarge, discord.TooLarge, "larger"},
		{"something else", http.StatusBadRequest, 50046, "did not take it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w, _, d := finished(t, two()[:1]...)
			// The message with the file, and then the file alone.
			w.discord.FailFiles(c.status, c.code)
			w.Release(w.admin, 200, d.ID, "See the file.", 0, d.Handed)
			r, s := w.Settled(w.admin, d.ID)
			if s != "posted: failed" || !strings.Contains(r.Files[0].Reason, c.why) {
				t.Errorf("it is %s, %+v", s, r)
			}
			apptest.Eventually(t, "the line", func() bool { return len(w.discord.Sent()) == 3 })
			if got := w.discord.Sent()[2].Content; !strings.Contains(got, "could not be added here") || strings.Contains(got, "a.txt") {
				t.Errorf("the thread hears %q", got)
			}
		})
	}
	t.Run("too early", func(t *testing.T) {
		t.Parallel()
		w, _, d := finished(t, two()...)
		w.discord.Fail("POST /messages", http.StatusTooManyRequests, 0, 1)
		w.Release(w.admin, 200, d.ID, "See the files.", 0, d.Handed)
		if _, s := w.Settled(w.admin, d.ID); s != "posted: posted posted" || !slices.Equal(w.shared(), []string{"text+first second"}) {
			t.Errorf("it is %s, posted %q", s, w.shared())
		}
	})
	t.Run("the thread is gone", func(t *testing.T) {
		t.Parallel()
		w, _, d := finished(t, two()...)
		w.discord.Fail("POST /messages", http.StatusNotFound, discord.UnknownChannel, 1)
		w.Release(w.admin, 200, d.ID, "See the files.", 0, d.Handed)
		if _, s := w.Settled(w.admin, d.ID); s != "posted: posted posted" || !slices.Equal(w.shared(), []string{"text+first second"}) {
			t.Errorf("it is %s, posted %q", s, w.shared())
		}
	})
}
