package slackbot_test

import (
	"slices"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
)

const sign = "hourglass_flowing_sand"

// signed waits until the message has the sign of a waiting question, or not.
func (w *world) signed(n int, want bool) {
	w.t.Helper()
	apptest.Eventually(w.t, "the sign", func() bool { return slices.Contains(w.slack.Reactions(dev, w.ts(n)), sign) == want })
}

// The message of whoever asked has a sign while the question waits, however it
// ends.
func TestSignWhileAQuestionWaits(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(w *world, id string, answer, decline, fail, expire func(string)){
		"answered": func(_ *world, id string, answer, _, _, _ func(string)) { answer(id) },
		"declined": func(_ *world, id string, _, decline, _, _ func(string)) { decline(id) },
		"failed":   func(_ *world, id string, _, _, fail, _ func(string)) { fail(id) },
		"expired":  func(_ *world, id string, _, _, _, expire func(string)) { expire(id) },
		// As the deletion of the conversation does.
		"canceled": func(w *world, _ string, _, _, _, _ func(string)) { w.Exec(`DELETE FROM conversations`) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, up := asking(t)
			w.Chat.FirstLook = time.Second
			w.slack.Mention(dev, w.msg(1, sarah, "<@UBOT> how long?", 0))
			w.signed(1, true)
			apptest.Eventually(t, "the question", func() bool { return w.Value(`SELECT state FROM space_questions`) == "waiting" })
			end(w, up.Inquiries()[0].ID, func(id string) { up.Answer(id, "A week.") }, func(id string) { up.Decline(id, "no") },
				func(id string) { up.Fail(id, "error") }, up.Expire)
			w.signed(1, false)
		})
	}
}

// A member allows the question of somebody else: the sign is on the message of
// who asked, from then on.
func TestSignAfterApproval(t *testing.T) {
	t.Parallel()
	w, up := asking(t)
	ts := w.shown()
	time.Sleep(100 * time.Millisecond)
	if got := w.slack.Reactions(dev, w.ts(1)); slices.Contains(got, sign) {
		t.Errorf("before it was sent: %v", got)
	}
	// The bot's sign allows nothing.
	w.slack.React(dev, ts, "UBOT", sign)
	w.slack.React(dev, ts, "UBOT", "white_check_mark")
	if up.Asks() != 0 {
		t.Fatal("the bot allowed it")
	}
	w.slack.React(dev, ts, sarah, "white_check_mark")
	w.signed(1, true)
	if got := w.slack.Reactions(dev, ts); len(got) != 0 {
		t.Errorf("on the message of the bot: %v", got)
	}
}

// Nothing waits for the sign.
func TestSignRefused(t *testing.T) {
	t.Parallel()
	w, up := asking(t)
	w.slack.Fail("reactions.add", "missing_scope")
	w.slack.Fail("reactions.remove", "missing_scope")
	w.Chat.FirstLook = time.Second
	w.slack.Mention(dev, w.msg(1, sarah, "<@UBOT> how long?", 0))
	w.posts(1)
	apptest.Eventually(t, "the question", func() bool { return w.Value(`SELECT state FROM space_questions`) == "waiting" })
	up.Answer(up.Inquiries()[0].ID, "A week.")
	w.posts(2)
}

// A sign that Slack may have put there, though it did not say so, goes too.
func TestSignWithoutAWord(t *testing.T) {
	t.Parallel()
	w, up := asking(t)
	w.Chat.FirstLook = time.Second
	w.slack.Fail("reactions.add", "internal_error")
	w.slack.Mention(dev, w.msg(1, sarah, "<@UBOT> how long?", 0))
	apptest.Eventually(t, "the question", func() bool { return w.Value(`SELECT state FROM space_questions`) == "waiting" })
	removed := w.slack.Calls("reactions.remove")
	up.Answer(up.Inquiries()[0].ID, "A week.")
	apptest.Eventually(t, "it is taken away", func() bool { return w.slack.Calls("reactions.remove") > removed })
}

// The sign is taken away also when the question ended while the server was not
// running.
func TestSignAfterRestart(t *testing.T) {
	t.Parallel()
	w, _ := asking(t)
	w.slack.Mention(dev, w.msg(1, sarah, "<@UBOT> how long?", 0))
	w.signed(1, true)
	w.Restart()
	w.Exec(`UPDATE space_questions SET state = 'ended'`)
	w.Work()
	w.signed(1, false)
}
