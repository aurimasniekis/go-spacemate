package slackbot_test

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/slackbot/slacktest"
)

// command sends a command of somebody else and fails unless it is acknowledged
// long before Slack gives up.
func (w *world) command() {
	w.t.Helper()
	began := time.Now()
	if ok := w.slack.Slash(dev, max, "help"); !ok || time.Since(began) > time.Second {
		w.t.Errorf("a command was acknowledged: %v, after %v", ok, time.Since(began))
	}
}

// Reading a thread holds up no other event.
func TestThreadSlowSlack(t *testing.T) {
	t.Parallel()
	for name, slow := range map[string]time.Duration{"slow": 1500 * time.Millisecond, "hanging": time.Minute} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := started(t)
			w.slack.Slow("conversations.replies", slow)
			var sent sync.WaitGroup
			for i := range 3 {
				sent.Go(func() {
					if !w.slack.Message(dev, "channel", w.msg(2+i, sarah, "and more", 1)) {
						t.Error("not acknowledged")
					}
				})
				time.Sleep(100 * time.Millisecond)
				w.command()
			}
			sent.Wait()
		})
	}
}

func (w *world) invocations() (n int) {
	w.t.Helper()
	if err := w.Store.Read().QueryRow("SELECT count(*) FROM invocations").Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// A mention is stored and acknowledged at once, also while a message of its
// thread waits to be read.
func TestThreadMentionNeverWaits(t *testing.T) {
	t.Parallel()
	w := started(t)
	w.Chat.ReadFor = time.Minute // so that the reading hangs, however long this takes
	w.slack.Slow("conversations.replies", time.Minute)
	w.say(w.msg(2, sarah, "hm", 1))
	if !w.slack.Mention(dev, w.msg(3, sarah, "<@UBOT> and this?", 1)) {
		t.Fatal("not acknowledged")
	}
	if n := w.invocations(); n != 2 {
		t.Errorf("%d requests", n)
	}
}

// The messages of a thread without a mention are answered in the order they
// came, and a mention does not wait for them. One answer each, also when
// Slack sends them again.
func TestThreadWaitingOrder(t *testing.T) {
	t.Parallel()
	w := started(t)
	w.Chat.ReadFor = time.Minute
	release := w.slack.HoldCalls("conversations.replies")
	first := w.msg(2, sarah, "the first", 1)
	w.say(first)
	w.say(first)
	mention := w.msg(3, sarah, "<@UBOT> the second", 1)
	if !w.slack.Mention(dev, mention) {
		t.Fatal("not acknowledged")
	}
	w.say(w.msg(4, sarah, "the third", 1))
	w.slack.Drop()
	apptest.Eventually(t, "the connection", w.slack.Connected)
	w.say(first)
	release()
	w.posts(4)
	w.quiet(4, 4)
	var asked []string
	for _, turn := range w.brain.Turns()[1:] {
		_, request := discussion(turn.Prompt)
		for _, n := range []string{"the first", "the second", "the third"} {
			if strings.Contains(request, n) {
				asked = append(asked, n)
			}
		}
	}
	if !slices.Equal(asked, []string{"the second", "the first", "the third"}) {
		t.Errorf("asked %q", asked)
	}
}

// A message without a mention that waits is not answered when a second person
// has written since; a mention is.
func TestThreadWaitingSecondPerson(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{"without a mention": "I disagree", "with a mention": "<@UBOT> me too"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := started(t)
			release := make(chan struct{})
			w.brain.Think(func(*apptest.Turn) string { <-release; return "Yes." })
			w.slack.Mention(dev, w.msg(2, sarah, "<@UBOT> and this?", 1))
			apptest.Eventually(t, "the second turn", func() bool { return len(w.brain.Turns()) == 2 })
			w.say(w.msg(3, sarah, "looks odd to me", 1))
			apptest.Eventually(t, "the remark", func() bool { return w.invocations() == 3 })
			want := 2
			if name == "with a mention" {
				w.slack.Mention(dev, w.msg(4, max, text, 1))
				want = 3
			} else {
				w.say(w.msg(4, max, text, 1))
			}
			close(release)
			w.posts(want)
			w.quiet(want, want)
		})
	}
}

// What waits is bounded: beyond that, and when it got old, a mention is needed.
// The server stops without waiting for a thread to be read.
func TestThreadWaitingBounds(t *testing.T) {
	t.Parallel()
	w := started(t)
	w.Chat.ReadFor = time.Minute // readings are held until released
	release := w.slack.HoldCalls("conversations.replies")
	for i := range 15 {
		w.say(w.msg(2+i, sarah, "and more", 1))
	}
	if !strings.Contains(w.Logs(), "too many wait") {
		t.Error("nothing was said about what was left alone")
	}
	release()
	// The first reading covers the ten that wait.
	w.posts(11)
	w.quiet(11, 11)
	w.Chat.WaitFor = 2 * time.Second
	release = w.slack.HoldCalls("conversations.replies")
	w.say(w.msg(30, sarah, "read slowly", 1))
	w.say(w.msg(31, sarah, "too old by then", 1))
	time.Sleep(w.Chat.WaitFor + 500*time.Millisecond)
	release()
	w.posts(12)
	w.quiet(12, 12)
	w.slack.Slow("conversations.replies", time.Minute)
	w.say(w.msg(32, sarah, "never read", 1))
}

func TestThreadRateLimited(t *testing.T) {
	t.Parallel()
	w := started(t)
	w.slack.Limit("conversations.replies")
	w.say(w.msg(2, sarah, "and since when?", 1))
	w.posts(2)
}

// Only what is newer than the last reading is read again, and a long thread
// that could only be read in part is read on from there.
func TestThreadReadOn(t *testing.T) {
	t.Parallel()
	w := started(t)
	w.slack.PageSize = 2
	for i := range 6 {
		w.slack.Say(dev, w.msg(2+i, sarah, "earlier", 1))
	}
	w.say(w.msg(10, sarah, "and since when?", 1))
	w.posts(2)
	before := w.slack.Calls("conversations.replies")
	w.say(w.msg(11, sarah, "and now?", 1))
	w.posts(3)
	// One page to see who wrote, and the answer reads all of it: five pages.
	if n := w.slack.Calls("conversations.replies") - before; n > 7 {
		t.Errorf("%d calls", n)
	}
}

// What somebody writes who may not use SpaceMate is dropped before the thread
// is read: nothing is stored and nothing counts.
func TestThreadRefusedStoresNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		channel, user, told string
	}{"a guest": {dev, guest, "link"}, "a channel without a space": {"C0NOSPACE", sarah, "not connected"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := setup(t)
			say := func(n int, text string, thread int) slacktest.Msg { return w.msg(n, c.user, text, thread) }
			w.slack.Mention(c.channel, say(1, "<@UBOT> what is open?", 0))
			if p := w.posts(1)[0]; !strings.Contains(p.Text, c.told) {
				t.Fatalf("told %+v", p)
			}
			before, calls := w.invocations(), w.slack.Calls("conversations.replies")
			for i := range 3 {
				if !w.slack.Message(c.channel, "channel", say(2+i, "secret chatter", 1)) {
					t.Fatal("not acknowledged")
				}
			}
			w.quiet(1, 0)
			if n := w.invocations(); n != before || w.kept("secret chatter") != 0 || strings.Contains(w.Logs(), "secret chatter") {
				t.Errorf("stored %d requests, %d messages", n-before, w.kept("secret chatter"))
			}
			if n := w.slack.Calls("conversations.replies"); n != calls {
				t.Errorf("the thread was read %d times", n-calls)
			}
			// With a mention as before.
			w.slack.Mention(c.channel, say(5, "<@UBOT> and now?", 1))
			if p := w.posts(2)[1]; !strings.Contains(p.Text, c.told) {
				t.Errorf("told %+v", p)
			}
		})
	}
}
