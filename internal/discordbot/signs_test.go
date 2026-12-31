package discordbot_test

import (
	"context"
	"slices"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
)

// signed waits until the message has the sign of a waiting question, or not.
func (w *world) signed(channel, message string, want bool) {
	w.t.Helper()
	apptest.Eventually(w.t, "the sign", func() bool { return slices.Contains(w.discord.Reactions(channel, message), "⏳") == want })
}

// The sign is on the message of whoever asked, in the channel or in a thread,
// and goes also when the question ended while nothing ran.
func TestSignWhileAQuestionWaits(t *testing.T) {
	t.Parallel()
	w := asking(t)
	top := w.discord.Tell(dev, by(sarah, at+"how long?"))
	w.signed(dev, top.ID, true)
	w.sent(1)
	w.Exec(`DELETE FROM space_questions`)
	inThread := w.discord.Tell(top.ID, by(sarah, "and for how long again?"))
	w.signed(top.ID, inThread.ID, true)
	w.sent(2)
	w.stop()
	w.Exec(`UPDATE space_questions SET state = 'ended'`)
	w.stop = w.StartJobs(context.Background())
	defer w.stop()
	w.signed(top.ID, inThread.ID, false)
}
