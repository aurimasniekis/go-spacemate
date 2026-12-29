package discordbot_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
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

// The text of a message asks Discord for nothing, and names no channel that is
// not of the request or of its space.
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

// Two servers in one space. A title names only the channel of the request. What
// a member asks names the space's channels of the same server, and no answer to
// a stranger names any.
func TestNamesOfChannels(t *testing.T) {
	t.Parallel()
	w := setup(t)
	const design = "606" // of acme, as closed is; lab is on the other server
	w.discord.Channel(closed, acme, "staff", 0, "")
	w.discord.Channel(design, acme, "design", 0, "")
	w.channel(closed, map[string]any{"members_only": true})
	w.channel(design, map[string]any{"members_only": true})
	w.link(max)
	// The bot gets to know both.
	w.discord.Tell(design, by(max, at+"help"))
	w.discord.Tell(lab, by(max, at+"help"))
	w.sent(3)
	both := "<#" + design + "> and <#" + lab + ">"
	noNames := func(what, text string) {
		t.Helper()
		if strings.Contains(text, "design") || strings.Contains(text, "#lab") {
			t.Errorf("%s names a channel: %s", what, text)
		}
	}

	// A stranger.
	refused := w.discord.Tell(closed, by(sarah, at+"see "+both+" in <#"+closed+">"))
	w.discord.Slash(closed, sarah, "task see "+both, "")
	chosen := w.discord.Say(closed, by(sarah, "see "+both))
	w.discord.Shortcut(closed, sarah, chosen)
	for _, s := range w.sent(6)[3:] {
		noNames("an answer to a stranger", s.Content)
	}
	if name := w.discord.Name(refused.ID); name != "see #channel and #channel in #staff" {
		t.Errorf("the thread of a stranger is called %q", name)
	}
	if len(w.brain.Turns()) != 0 || len(w.tasks()) != 0 {
		t.Fatal("the stranger was not refused")
	}

	// A member.
	asked := w.discord.Tell(closed, by(max, at+"compare "+both))
	w.sent(7)
	if name := w.discord.Name(asked.ID); name != "compare #channel and #channel" {
		t.Errorf("the thread of a member is called %q", name)
	}
	if p := w.brain.Last().Prompt; !strings.Contains(p, "compare #design and #channel") {
		t.Errorf("mention: %s", p)
	}
	w.discord.Slash(closed, max, "task Tidy "+both, "")
	w.sent(8)
	if list := w.tasks(); len(list) != 1 || list[0].Title != "Tidy #design and #channel" {
		t.Errorf("command: %+v", list)
	}
	chosen = w.discord.Say(closed, by(max, "move "+both))
	w.discord.Shortcut(closed, max, chosen)
	w.sent(9)
	if p := w.brain.Last().Prompt; !strings.Contains(p, "move #design and #channel") || strings.Contains(p, "#lab") {
		t.Errorf("shortcut: %s", p)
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
