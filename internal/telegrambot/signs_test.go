package telegrambot_test

import (
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
)

// Telegram has no ⏳ to react with.
func TestSignWhileAQuestionWaits(t *testing.T) {
	t.Parallel()
	w, f, up := asking(t, "administrator")
	w.Chat.FirstLook = time.Second
	m := w.push(w.message(user(1, "Ann"), group, "@spacemate_bot how long?"))
	apptest.Eventually(t, "the sign", func() bool { return f.sign(m.MessageID) == "👀" })
	apptest.Eventually(t, "the question", func() bool { return w.Value(`SELECT state FROM space_questions`) == "waiting" })
	up.Decline(up.Inquiries()[0].ID, "no")
	apptest.Eventually(t, "no sign", func() bool { return f.sign(m.MessageID) == "" })
}
