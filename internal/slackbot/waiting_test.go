package slackbot_test

import (
	"slices"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
)

// An earlier request of a thread does not forget the message a waiting shortcut
// is about, though it does not see it.
func TestWaitingShortcutKeepsItsFile(t *testing.T) {
	t.Parallel()
	w := setup(t)
	release := make(chan struct{})
	w.brain.Think(func(*apptest.Turn) string {
		switch len(w.brain.Turns()) {
		case 1:
			<-release
		case 2:
			w.assistant(map[string]any{"enabled": false})
		}
		return "ok"
	})
	w.slack.Mention(dev, w.msg(1, sarah, "<@UBOT> one", 0))
	apptest.Eventually(t, "the first request", func() bool { return len(w.brain.Turns()) == 1 })
	w.slack.Mention(dev, w.msg(2, sarah, "<@UBOT> two", 1))
	m := with(w.msg(3, max, "look", 1), w.slack.Upload("F1", "shot.png", picture(t)))
	w.slack.Shortcut(dev, sarah, m)
	apptest.Eventually(t, "both waiting", func() bool {
		var n int
		err := w.Store.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM invocations WHERE state = 'queued'`).Scan(&n)
		return err == nil && n == 2
	})
	close(release)
	w.posts(3)
	if got := w.taskFiles("ORB-1"); !slices.Equal(got, []string{"shot.png"}) {
		t.Errorf("the task has %v", got)
	}
}
