package slackbot_test

import (
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/slackbot/slacktest"
)

// say sends a message of a public channel that addresses nobody.
func (w *world) say(m slacktest.Msg) {
	w.t.Helper()
	if !w.slack.Message(dev, "channel", m) {
		w.t.Fatal("not acknowledged")
	}
}

// started is a thread SpaceMate answered in: Sarah mentioned it at the top of
// the channel, with message 1.
func started(t *testing.T) *world {
	t.Helper()
	w := setup(t)
	w.brain.Think(func(*apptest.Turn) string { return "Yes." })
	w.slack.Mention(dev, w.msg(1, sarah, "<@UBOT> is this known?", 0))
	w.posts(1)
	return w
}

// stored counts the messages of all conversations that have this text.
func (w *world) kept(text string) (n int) {
	w.t.Helper()
	if err := w.Store.Read().QueryRow("SELECT count(*) FROM conversation_messages WHERE instr(content, ?) > 0", text).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// One person goes on without a mention until another one writes.
func TestThreadWithOnePerson(t *testing.T) {
	t.Parallel()
	w := started(t)
	w.say(w.msg(2, sarah, "and since when?", 1))
	p := w.posts(2)[1]
	if p.Thread != w.ts(1) || !strings.HasPrefix(p.Text, "<@USARAH> ") {
		t.Errorf("answered %+v", p)
	}
	if _, request := discussion(w.brain.Last().Prompt); !strings.Contains(request, "and since when?") {
		t.Errorf("prompt: %s", request)
	}
	w.say(w.msg(3, max, "secret chatter between people", 1))
	w.say(w.msg(4, sarah, "secret chatter in reply", 1))
	w.say(w.msg(5, max, "more secret chatter", 1))
	w.quiet(2, 2)
	if w.kept("secret chatter") != 0 || strings.Contains(w.Logs(), "secret chatter") {
		t.Error("what was said without a mention was kept")
	}
	w.slack.Mention(dev, w.msg(6, sarah, "<@UBOT> and now?", 1))
	w.posts(3)
	w.slack.Mention(dev, w.msg(7, max, "<@UBOT> me too", 1))
	w.posts(4)
	w.say(w.msg(8, sarah, "thanks", 1))
	w.quiet(4, 4)
}

// Slack sends a mention twice, and any event again.
func TestThreadOneAnswer(t *testing.T) {
	t.Parallel()
	w := started(t)
	m := w.msg(2, sarah, "<@UBOT> once", 1)
	w.slack.Mention(dev, m)
	w.say(m)
	w.posts(2)
	next := w.msg(3, sarah, "and then?", 1)
	w.say(next)
	w.say(next)
	w.posts(3)
	w.slack.Drop()
	apptest.Eventually(t, "the connection", w.slack.Connected)
	w.say(next)
	w.quiet(3, 3)
}

func TestThreadUnderAnothersMessage(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.slack.Say(dev, w.msg(1, max, "The panel is cut off", 0))
	w.slack.Mention(dev, w.msg(2, sarah, "<@UBOT> is this known?", 1))
	w.posts(1)
	w.say(w.msg(3, sarah, "and since when?", 1))
	w.quiet(1, 1)
}

// Also when nobody heard the other one, or what they wrote is gone.
func TestThreadSecondPersonUnheard(t *testing.T) {
	t.Parallel()
	for name, other := range map[string]func(w *world, m slacktest.Msg){
		"written while away": func(w *world, m slacktest.Msg) { w.slack.Say(dev, m) },
		"deleted since":      func(w *world, m slacktest.Msg) { w.say(m); w.slack.Delete(dev, m.TS) },
		"only a sticker":     func(w *world, m slacktest.Msg) { m.Sub = "me_message"; w.say(m); w.slack.Delete(dev, m.TS) },
		"read by SpaceMate": func(w *world, m slacktest.Msg) {
			w.slack.Say(dev, m)
			w.slack.Mention(dev, w.msg(3, sarah, "<@UBOT> what did he say?", 1))
			w.posts(2)
			w.slack.Delete(dev, m.TS)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := started(t)
			other(w, w.msg(2, max, "I disagree", 1))
			before := len(w.slack.Posts())
			if name == "read by SpaceMate" {
				before = 2
			}
			w.say(w.msg(4, sarah, "and since when?", 1))
			w.quiet(before, before)
			// For good: whatever is still to be seen of the other one.
			w.slack.Delete(dev, w.ts(2))
			w.say(w.msg(5, sarah, "hello?", 1))
			w.quiet(before, before)
		})
	}
}

// What is never answered without a mention, in a thread with one person and
// elsewhere.
func TestThreadWhatNeedsAMention(t *testing.T) {
	t.Parallel()
	w := started(t)
	w.slack.Say(dev, w.msg(2, max, "another thread", 0))
	calls := w.slack.Calls("conversations.replies")
	w.say(w.msg(3, sarah, "at the top of the channel", 0))
	w.say(w.msg(4, sarah, "in a thread without SpaceMate", 2))
	if n := w.slack.Calls("conversations.replies"); n != calls {
		t.Errorf("Slack was asked %d times about messages that cannot be requests", n-calls)
	}
	for i, text := range []string{"<@UMAX> look", "<@UMAX|max> look", "<!subteam^S1> look", "<!here> look", "<!channel> look", ""} {
		w.say(w.msg(10+i, sarah, text, 1))
	}
	for i, sub := range []string{"channel_join", "me_message", "bot_message"} {
		m := w.msg(20+i, sarah, "a system message", 1)
		m.Sub = sub
		w.say(m)
	}
	robot := w.msg(30, sarah, "from a bot", 1)
	robot.BotID = "B9"
	w.say(robot)
	w.say(w.msg(31, slacktest.Bot, "its own", 1))
	for i, sub := range []string{"message_changed", "message_deleted"} {
		w.slack.Event(map[string]any{"type": "message", "subtype": sub, "channel": dev, "channel_type": "channel", "ts": w.ts(40 + i), "thread_ts": w.ts(1)})
	}
	w.slack.Event(map[string]any{"type": "message", "user": sarah, "text": "edited", "edited": map[string]any{"user": sarah, "ts": w.ts(42)}, "channel": dev, "channel_type": "channel", "ts": w.ts(42), "thread_ts": w.ts(1)})
	w.quiet(1, 1)
	// None of that was another person.
	w.say(w.msg(50, sarah, "and since when?", 1))
	w.posts(2)
}

// The answer to a shortcut is for one person only: SpaceMate takes no part.
func TestThreadOfAShortcut(t *testing.T) {
	t.Parallel()
	w := setup(t)
	m := w.msg(1, sarah, "Please export the calendar", 0)
	w.slack.Say(dev, m)
	w.slack.Shortcut(dev, sarah, m)
	w.posts(1)
	turns := len(w.brain.Turns())
	w.say(w.msg(2, sarah, "as ICS", 1))
	w.quiet(1, turns)
}

// A thread that cannot be read needs a mention, and is left alone for a while.
func TestThreadUnreadable(t *testing.T) {
	t.Parallel()
	w := started(t)
	w.Chat.ReadPause = time.Second
	w.slack.Fail("conversations.replies", "missing_scope")
	w.say(w.msg(2, sarah, "and since when?", 1))
	w.quiet(1, 1)
	w.slack.Fail("conversations.replies", "")
	w.say(w.msg(3, sarah, "too soon", 1))
	w.quiet(1, 1)
	time.Sleep(time.Second)
	w.say(w.msg(4, sarah, "and now?", 1))
	w.posts(2)
}

// Who was told that they cannot use SpaceMate here is not told again.
func TestThreadWithoutAccess(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.slack.Mention(dev, w.msg(1, guest, "<@UBOT> what is open?", 0))
	if p := w.posts(1)[0]; !strings.Contains(p.Text, "link") {
		t.Errorf("told %+v", p)
	}
	w.say(w.msg(2, guest, "hello?", 1))
	w.say(w.msg(3, guest, "status ORB-1", 1))
	w.quiet(1, 0)
}
