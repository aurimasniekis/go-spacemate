package discordbot_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
)

// command sends a command of somebody else and fails unless it is acknowledged
// long before Discord gives up.
func (w *world) command() {
	w.t.Helper()
	began := time.Now()
	token := w.discord.Slash(dev, max, "help", "")
	for !w.discord.Deferred(token) && time.Since(began) < 3*time.Second {
		time.Sleep(10 * time.Millisecond)
	}
	if took := time.Since(began); took > time.Second {
		w.t.Errorf("a command was acknowledged after %v", took)
	}
}

// Reading a thread holds up no other event.
func TestThreadSlowDiscord(t *testing.T) {
	t.Parallel()
	for name, slow := range map[string]time.Duration{"slow": 1500 * time.Millisecond, "hanging": time.Minute} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, thread := started(t)
			w.discord.Slow("GET /messages", slow)
			for range 3 {
				w.discord.Tell(thread, by(sarah, "and more"))
				w.command()
			}
		})
	}
}

// A mention is stored at once, also while a message of its thread waits to be
// read: waiting only in memory, it would be lost in a crash.
func TestThreadMentionNeverWaits(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	w.Chat.ReadFor = time.Minute // so that the reading hangs, however long this takes
	w.discord.Slow("GET /messages", time.Minute)
	w.discord.Tell(thread, by(sarah, "hm"))
	w.discord.Tell(thread, by(sarah, at+"and this?"))
	apptest.Eventually(t, "the mention", func() bool { return w.count("invocations WHERE instr(request, 'and this?') > 0") == 1 })
}

// A mention behind a waiting message that cannot be stored for a while comes
// again, and is not lost.
func TestThreadMentionStoreFails(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	w.discord.Slow("GET /messages", 300*time.Millisecond)
	w.exec(`CREATE TRIGGER full BEFORE INSERT ON invocations BEGIN SELECT RAISE(FAIL, 'the disk is full'); END`)
	w.discord.Tell(thread, by(sarah, "hm"))
	w.discord.Tell(thread, by(sarah, at+"and this?"))
	time.Sleep(time.Second) // longer than the reading takes
	w.exec(`DROP TRIGGER full`)
	apptest.Eventually(t, "the mention", func() bool { return w.count("invocations WHERE instr(request, 'and this?') > 0") == 1 })
}

// The messages of a thread without a mention are answered in the order they
// came, and a mention does not wait for them. One answer each, also when
// Discord sends them again.
func TestThreadWaitingOrder(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	w.Chat.ReadFor = time.Minute
	release := w.discord.HoldCalls("GET /messages")
	first := w.discord.Tell(thread, by(sarah, "the first"))
	w.discord.Tell(thread, by(sarah, at+"the second"))
	w.discord.Tell(thread, by(sarah, "the third"))
	w.discord.Drop(0)
	w.connected()
	w.discord.Event("MESSAGE_CREATE", first)
	apptest.Eventually(t, "the mention", func() bool { return w.count("invocations") == 2 })
	release()
	w.sent(4)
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
	for name, text := range map[string]string{"without a mention": "I disagree", "with a mention": at + "me too"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, thread := started(t)
			release := make(chan struct{})
			w.brain.Think(func(*apptest.Turn) string { <-release; return "Yes." })
			w.discord.Tell(thread, by(sarah, at+"and this?"))
			apptest.Eventually(t, "the second turn", func() bool { return len(w.brain.Turns()) == 2 })
			w.discord.Tell(thread, by(sarah, "looks odd to me"))
			apptest.Eventually(t, "the remark", func() bool { return w.count("invocations") == 3 })
			w.discord.Tell(thread, by(max, text))
			want := 2
			if name == "with a mention" {
				want = 3
				apptest.Eventually(t, "the mention", func() bool { return w.count("invocations") == 4 })
			}
			apptest.Eventually(t, "the second person", func() bool { return w.count("conversations WHERE shared = 1") == 1 })
			close(release)
			w.sent(want)
			w.quiet(want, want)
		})
	}
}

// A long thread is read once, then only what is newer.
func TestThreadReadOn(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	for range 250 {
		w.discord.Say(thread, by(sarah, "earlier"))
	}
	w.discord.Tell(thread, by(sarah, "and since when?"))
	w.sent(2)
	before := w.discord.Calls("GET /messages")
	w.discord.Tell(thread, by(sarah, "and now?"))
	w.sent(3)
	// One page to see who wrote, and the three of the history for the answer.
	if n := w.discord.Calls("GET /messages") - before; n > 4 {
		t.Errorf("%d calls", n)
	}
}

func TestThreadRateLimited(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	w.discord.Limit("GET /messages", 1)
	w.discord.Tell(thread, by(sarah, "and since when?"))
	w.sent(2)
}

// The server stops without waiting for a thread to be read.
func TestThreadWaitingAtStop(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	w.discord.Slow("GET /messages", time.Minute)
	for range 3 {
		w.discord.Tell(thread, by(sarah, "and more"))
	}
	w.discord.Tell(thread, by(sarah, at+"and this?"))
	apptest.Eventually(t, "the mention", func() bool { return w.count("invocations") == 2 })
	began := time.Now()
	w.stop()
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("stopping took %v", took)
	}
	// The mention did not wait for them.
	if n := w.count("invocations"); n != 2 {
		t.Errorf("%d requests", n)
	}
}

// What somebody writes who may not use SpaceMate is dropped before the thread
// is read: nothing is stored and nothing counts.
func TestThreadRefusedStoresNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ change, told string }{
		"members only":  {"UPDATE chat_bindings SET members_only = 1", "link"},
		"without space": {"UPDATE chat_bindings SET space_id = NULL", "not connected"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := setup(t)
			w.exec(c.change)
			m := w.discord.Tell(dev, by(sarah, at+"what is open?"))
			if p := w.sent(1)[0]; !strings.Contains(p.Content, c.told) {
				t.Fatalf("told %+v", p)
			}
			before, calls := w.count("invocations"), w.discord.Calls("GET /messages")
			for range 3 {
				w.discord.Tell(m.ID, by(sarah, "secret chatter"))
			}
			w.quiet(1, 0)
			if n := w.count("invocations"); n != before || w.kept("secret chatter") != 0 {
				t.Errorf("stored %d requests, %d messages", n-before, w.kept("secret chatter"))
			}
			if n := w.discord.Calls("GET /messages"); n != calls {
				t.Errorf("the thread was read %d times", n-calls)
			}
			// With a mention as before.
			w.discord.Tell(m.ID, by(sarah, at+"and now?"))
			apptest.Eventually(t, "the answer", func() bool { return len(w.discord.Sent()) >= 2 })
			if p := w.discord.Sent()[1]; !strings.Contains(p.Content, c.told) {
				t.Errorf("told %+v", p)
			}
		})
	}
}
