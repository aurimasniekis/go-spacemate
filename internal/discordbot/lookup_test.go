package discordbot_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
	"github.com/aurimasniekis/go-spacemate/internal/discordbot/discordtest"
)

const (
	closed  = "604" // a members-only channel of acme
	secret  = "699" // a channel of the other server, connected to nothing
	unknown = "605" // a channel the bot has not asked about yet
)

// patient shortens the times and connects again, so that they count.
func (w *world) patient(quiet, refused, giveUp time.Duration) {
	w.t.Helper()
	w.Discord.Patience(quiet, refused, giveUp)
	w.admin.Put(200, "/api/v1/settings/discord", map[string]any{"enabled": false}, nil)
	apptest.Eventually(w.t, "the end of the connection", func() bool { return w.Discord.Status().State != "connected" })
	w.admin.Put(200, "/api/v1/settings/discord", map[string]any{"enabled": true}, nil)
	w.connected()
}

// The text of a message asks Discord for nothing, and names no channel but that
// of the request.
func TestChannelsInText(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.discord.Channel(closed, acme, "staff", 0, "")
	w.discord.Channel(secret, other, "layoffs-in-march", 0, "")
	w.channel(closed, map[string]any{"members_only": true})

	// The bot gets to know the other server's channel.
	w.discord.Tell(secret, by(max, at+"help"))
	w.sent(1)
	marks := "<#" + secret + ">"
	for i := range 80 {
		marks += " <#" + strconv.Itoa(800000+i) + ">"
	}
	m := w.discord.Tell(closed, by(sarah, at+"look <#"+secret+"> at "+marks))
	w.discord.Slash(closed, sarah, "look "+marks, "")
	beside := w.discord.Slash(lab, max, "help", "")
	start := time.Now()
	apptest.Eventually(t, "the other command", func() bool { return w.discord.Deferred(beside) })
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("acknowledged after %s", d)
	}
	w.sent(4)
	for i := range 80 {
		if n := w.discord.Calls("GET /channels/" + strconv.Itoa(800000+i)); n != 0 {
			t.Fatalf("%d lookups of an invented channel", n)
		}
	}
	if name := w.discord.Name(m.ID); !strings.HasPrefix(name, "look #channel at #channel") {
		t.Errorf("the thread is called %q", name)
	}
	for _, s := range w.discord.Sent() {
		if strings.Contains(s.Content, "layoffs") {
			t.Errorf("said %q", s.Content)
		}
	}
}

// Only the channel of the request is named, whoever asks and wherever: not a
// members-only channel of the same server and space either.
func TestNamesOfChannels(t *testing.T) {
	t.Parallel()
	w := setup(t)
	const design = "606" // of acme, as dev is; lab is on the other server
	w.discord.Channel(closed, acme, "staff", 0, "")
	w.discord.Channel(design, acme, "design", 0, "")
	w.channel(closed, map[string]any{"members_only": true})
	w.channel(design, map[string]any{"members_only": true})
	w.link(max)
	// The bot gets to know both.
	w.discord.Tell(design, by(max, at+"help"))
	w.discord.Tell(lab, by(max, at+"help"))
	n := 3 // with the answer to the code
	w.sent(n)
	others := "<#" + design + "> and <#" + lab + ">"
	// next waits for one more answer.
	next := func() {
		t.Helper()
		n++
		w.sent(n)
	}

	for _, c := range []struct {
		who             discord.User
		channel, itself string
	}{
		{sarah, closed, "#staff"}, // refused
		{sarah, dev, "#orbit-dev"},
		{max, closed, "#staff"},
		{max, dev, "#orbit-dev"},
	} {
		text := "see " + others + " in <#" + c.channel + ">"
		asked := w.discord.Tell(c.channel, by(c.who, at+text))
		next()
		if name := w.discord.Name(asked.ID); name != "see #channel and #channel in "+c.itself {
			t.Errorf("%s in %s: the thread is called %q", c.who.Global, c.itself, name)
		}
		w.discord.Slash(c.channel, c.who, "task "+text, "")
		next()
		w.discord.Shortcut(c.channel, c.who, w.discord.Say(c.channel, by(c.who, text)))
		next()
	}

	said := []string{}
	for _, turn := range w.brain.Turns() {
		said = append(said, turn.Prompt)
	}
	for _, task := range w.tasks() {
		said = append(said, task.Title)
	}
	for _, s := range w.discord.Sent()[3:] {
		said = append(said, s.Content)
	}
	all := strings.Join(said, "\n")
	for _, name := range []string{"design", "#lab"} {
		if strings.Contains(all, name) {
			t.Errorf("%q is named: %s", name, all)
		}
	}
	// The assistant was asked and tasks were proposed, with the own name.
	if !strings.Contains(all, "see #channel and #channel in #orbit-dev") || len(w.tasks()) == 0 {
		t.Errorf("said: %s", all)
	}
}

func TestRefusedThreadName(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.brain.Think(func(*apptest.Turn) string { return "Here." })
	w.discord.Fail("POST /threads", http.StatusBadRequest, 50035, 1)
	m := w.discord.Tell(dev, by(sarah, at+"a name Discord does not take"))
	if p := w.sent(1)[0]; p.Channel != m.ID || w.discord.Name(m.ID) != "SpaceMate" {
		t.Errorf("answered %+v in %q", p, w.discord.Name(m.ID))
	}
}

func TestRefusedLookupIsForgotten(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.patient(0, 100*time.Millisecond, time.Hour)
	w.discord.Channel(unknown, acme, "later", 0, "")
	w.discord.Fail("GET /channels/"+unknown, http.StatusForbidden, 50001, 1)
	w.discord.Tell(unknown, by(sarah, at+"help"))
	w.quiet(0, 0)
	w.discord.Tell(unknown, by(sarah, at+"help"))
	w.sent(1)
	if !strings.Contains(w.Logs(), "Discord does not show it") {
		t.Error("nothing says why the first was not answered")
	}
}

func TestCommandInHiddenChannel(t *testing.T) {
	t.Parallel()
	w := setup(t)
	// A thread without its channel says too little, so the bot has to ask.
	w.discord.Channel(unknown, acme, "hidden", 11, "")
	w.discord.Fail("GET /channels/"+unknown, http.StatusForbidden, 50001, 1)
	w.discord.Slash(unknown, sarah, "help", "")
	apptest.Eventually(t, "the log line", func() bool {
		return strings.Contains(w.Logs(), "a Discord command is in a channel Discord does not show the bot")
	})
	w.quiet(0, 0)
}

// After a channel was given up, further requests in it are not waited for again
// for a while, until Discord answers about it.
func TestLookupNotWaitedForAgain(t *testing.T) {
	t.Parallel()
	w := setup(t)
	const wait = 3 * time.Second
	w.patient(100*time.Millisecond, 100*time.Millisecond, wait)
	w.discord.Channel(unknown, acme, "broken", 0, "")
	broken := func() { w.discord.Fail("GET /channels/"+unknown, http.StatusInternalServerError, 0, -1) }
	dropped := func() int { return strings.Count(w.Logs(), "a Discord message is dropped") }
	tell := func() { w.discord.Tell(unknown, by(sarah, at+"help")) }
	within := func(d time.Duration, what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(d); !done(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("no " + what)
			}
		}
	}
	broken()
	tell()
	within(time.Minute, "first drop", func() bool { return dropped() == 1 })

	tries := w.discord.Calls("GET /channels/" + unknown)
	tell()
	within(wait*2/3, "drop at once", func() bool { return dropped() == 2 })
	if n := w.discord.Calls("GET /channels/"+unknown) - tries; n != 1 {
		t.Errorf("%d attempts", n)
	}

	// Discord answers, if only to refuse: the next failure is waited for again.
	w.discord.Fail("GET /channels/"+unknown, http.StatusForbidden, 50001, 1)
	tell()
	within(wait*2/3, "answer", func() bool { return strings.Contains(w.Logs(), "Discord does not show it") })
	time.Sleep(200 * time.Millisecond) // the refusal is forgotten
	broken()
	tries = w.discord.Calls("GET /channels/" + unknown)
	tell()
	within(time.Minute, "second attempt", func() bool { return w.discord.Calls("GET /channels/"+unknown) >= tries+2 })
	if n := dropped(); n != 2 {
		t.Errorf("%d dropped", n)
	}
}

// A channel Discord keeps failing to tell about holds up the others, but not for
// ever, and the status says so.
func TestLookupGivenUp(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.patient(300*time.Millisecond, time.Minute, time.Second)
	w.discord.Channel(unknown, acme, "broken", 0, "")
	w.discord.Fail("GET /channels/"+unknown, http.StatusInternalServerError, 0, -1)
	// All of Discord fails: nothing is given up.
	w.discord.Fail("GET /users/@me", http.StatusInternalServerError, 0, -1)
	w.discord.Tell(unknown, by(sarah, at+"help"))
	w.discord.Tell(dev, by(max, at+"help"))
	apptest.Eventually(t, "the status", func() bool {
		s := w.Discord.Status()
		return s.State == chat.Failing && strings.Contains(s.Error, "a message waits")
	})
	time.Sleep(2500 * time.Millisecond)
	if n := len(w.discord.Sent()); n != 0 {
		t.Fatalf("%d messages", n)
	}
	w.discord.Fail("GET /users/@me", http.StatusInternalServerError, 0, 0)
	// The attempts get further apart, so this takes longer than usual.
	for deadline := time.Now().Add(time.Minute); len(w.discord.Sent()) == 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the other is not answered")
		}
	}
	if p := w.discord.Sent()[0]; p.Channel == unknown || !strings.Contains(p.Content, discordtest.Person("702", "Max").ID) {
		t.Errorf("answered %+v", p)
	}
	w.connected()
	if n := strings.Count(w.Logs(), "a Discord message is dropped"); n != 1 {
		t.Errorf("%d lines", n)
	}
	w.quiet(1, 0)
}
