package discordbot_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
	"github.com/aurimasniekis/go-spacemate/internal/discordbot/discordtest"
)

// started is a thread SpaceMate answered in: Sarah mentioned it in the channel.
// It returns the ID of the thread.
func started(t *testing.T, change ...func(*discordtest.Server)) (*world, string) {
	t.Helper()
	w := setup(t, change...)
	w.brain.Think(func(*apptest.Turn) string { return "Yes." })
	m := w.discord.Tell(dev, by(sarah, at+"is this known?"))
	w.sent(1)
	return w, m.ID
}

// kept counts the messages of all conversations that have this text.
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
	w, thread := started(t)
	w.discord.Tell(thread, by(sarah, "and since when?"))
	p := w.sent(2)[1]
	if p.Channel != thread || !strings.HasPrefix(p.Content, "<@"+sarah.ID+"> ") {
		t.Errorf("answered %+v", p)
	}
	if _, request := discussion(w.brain.Last().Prompt); !strings.Contains(request, "and since when?") {
		t.Errorf("prompt: %s", request)
	}
	w.discord.Tell(thread, by(max, "secret chatter between people"))
	w.discord.Tell(thread, by(sarah, "secret chatter in reply"))
	w.discord.Tell(thread, by(max, "more secret chatter"))
	w.quiet(2, 2)
	if w.kept("secret chatter") != 0 {
		t.Error("what was said without a mention was kept")
	}
	w.discord.Tell(thread, by(sarah, at+"and now?"))
	w.sent(3)
	w.discord.Tell(thread, by(max, at+"me too"))
	w.sent(4)
	w.discord.Tell(thread, by(sarah, "thanks"))
	w.quiet(4, 4)
}

// Discord sends events again after the connection ends.
func TestThreadOneAnswer(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	m := w.discord.Tell(thread, by(sarah, "and then?"))
	w.sent(2)
	w.discord.Event("MESSAGE_CREATE", m)
	w.discord.Drop(0)
	w.connected()
	w.discord.Event("MESSAGE_CREATE", m)
	w.quiet(2, 2)
}

func TestThreadUnderAnothersMessage(t *testing.T) {
	t.Parallel()
	w := setup(t)
	root := w.discord.Say(dev, by(max, "The panel is cut off"))
	w.discord.Channel(root.ID, acme, "panel", 11, dev)
	w.discord.Say(root.ID, discord.Message{Type: discord.ThreadStarter, Author: max, Referenced: &root})
	w.discord.Tell(root.ID, by(sarah, at+"is this known?"))
	w.sent(1)
	w.discord.Tell(root.ID, by(sarah, "and since when?"))
	w.quiet(1, 1)
}

// A post of a forum has its first message in the thread.
func TestThreadForumPost(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		first    discord.User
		deleted  bool
		answered int
	}{"one's own": {sarah, false, 2}, "another's": {max, false, 1}, "deleted": {sarah, true, 1}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := setup(t)
			post := w.discord.Next()
			w.discord.Channel(post, acme, "an idea", 11, forum)
			first := by(c.first, "An idea")
			first.ID = post
			w.discord.Say(post, first)
			w.discord.Tell(post, by(sarah, at+"is this known?"))
			w.sent(1)
			if c.deleted {
				w.discord.Delete(post, post)
			}
			w.discord.Tell(post, by(sarah, "and since when?"))
			if c.answered == 2 {
				w.sent(2)
				return
			}
			w.quiet(1, 1)
		})
	}
}

// Also when nobody heard the other one, or what they wrote is gone.
func TestThreadSecondPersonUnheard(t *testing.T) {
	t.Parallel()
	for name, other := range map[string]func(w *world, thread string){
		"written while away": func(w *world, thread string) {
			m := w.discord.Say(thread, by(max, "I disagree"))
			w.discord.Tell(thread, by(sarah, "and since when?"))
			w.quiet(1, 1)
			w.discord.Delete(thread, m.ID)
		},
		"deleted since": func(w *world, thread string) {
			m := w.discord.Tell(thread, by(max, "I disagree"))
			w.discord.Delete(thread, m.ID)
		},
		"read by SpaceMate": func(w *world, thread string) {
			m := w.discord.Say(thread, by(max, "I disagree"))
			w.discord.Tell(thread, by(sarah, at+"what did he say?"))
			w.sent(2)
			w.discord.Delete(thread, m.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, thread := started(t)
			other(w, thread)
			before := len(w.discord.Sent())
			if name == "read by SpaceMate" {
				before = 2
				w.sent(2)
			}
			w.discord.Tell(thread, by(sarah, "hello?"))
			w.quiet(before, before)
		})
	}
}

func TestThreadWhatNeedsAMention(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	lone := w.discord.Say(dev, by(max, "another thread"))
	w.discord.Channel(lone.ID, acme, "lone", 11, dev)
	calls := w.discord.Calls("GET /messages")
	w.discord.Tell(dev, by(sarah, "at the top of the channel"))
	w.discord.Tell(lone.ID, by(sarah, "in a thread without SpaceMate"))
	w.quiet(1, 1)
	if n := w.discord.Calls("GET /messages"); n != calls {
		t.Errorf("Discord was asked %d times about messages that cannot be requests", n-calls)
	}
	mentioning := by(sarah, "<@702> look")
	mentioning.Mentions = []discord.User{max}
	everyone := by(sarah, "@here look")
	everyone.MentionEveryone = true
	role := by(sarah, "<@&77> look")
	role.MentionRoles = []string{"77"}
	webhook := by(sarah, "from a webhook")
	webhook.WebhookID = "9"
	for _, m := range []discord.Message{mentioning, everyone, role, webhook, by(robot, "from a bot"), {Author: sarah, Type: 6}, {Author: sarah}} {
		w.discord.Tell(thread, m)
	}
	edited := w.discord.Say(thread, by(sarah, "edited"))
	w.discord.Event("MESSAGE_UPDATE", edited)
	w.discord.Event("MESSAGE_DELETE", map[string]any{"id": edited.ID, "channel_id": thread})
	w.quiet(1, 1)
	// None of that was another person.
	w.discord.Tell(thread, by(sarah, "and since when?"))
	w.sent(2)
}

// A reply pings whom it replies to: that is a mention of somebody else.
func TestThreadReply(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	list := w.discord.Sent()
	answer := discord.Message{ID: list[0].ID, Author: discord.User{ID: discordtest.Bot, Bot: true}, Content: list[0].Content}
	m := reply(sarah, "and since when?", answer)
	m.Mentions = []discord.User{answer.Author}
	w.discord.Tell(thread, m)
	w.sent(2)
}

// A thread that cannot be read needs a mention, and is left alone for a while.
func TestThreadUnreadable(t *testing.T) {
	t.Parallel()
	w, thread := started(t)
	w.Chat.ReadPause = time.Second
	w.discord.Fail("GET /messages", http.StatusForbidden, 50001, -1)
	w.discord.Tell(thread, by(sarah, "and since when?"))
	w.quiet(1, 1)
	w.discord.Fail("GET /messages", 0, 0, 0)
	w.discord.Tell(thread, by(sarah, "too soon"))
	w.quiet(1, 1)
	time.Sleep(time.Second)
	w.discord.Tell(thread, by(sarah, "and now?"))
	w.sent(2)
}

// Without the intent nothing changes.
func TestThreadWithoutContentIntent(t *testing.T) {
	t.Parallel()
	w, thread := started(t, func(s *discordtest.Server) { s.Reads(false) })
	if !slices.Contains(w.Discord.Status().Missing, "Message Content Intent") {
		t.Fatalf("status: %+v", w.Discord.Status())
	}
	w.discord.Tell(thread, by(sarah, "and since when?"))
	answer := discord.Message{ID: w.discord.Sent()[0].ID, Author: discord.User{ID: discordtest.Bot, Bot: true}}
	m := reply(sarah, "and now?", answer)
	m.Mentions = []discord.User{answer.Author} // then Discord shows the text
	w.discord.Tell(thread, m)
	w.quiet(1, 1)
}

// Who was told that they cannot use SpaceMate here is not told again.
func TestThreadWithoutAccess(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.exec("UPDATE chat_bindings SET members_only = 1")
	m := w.discord.Tell(dev, by(sarah, at+"what is open?"))
	if p := w.sent(1)[0]; !strings.Contains(p.Content, "link") {
		t.Errorf("told %+v", p)
	}
	w.discord.Tell(m.ID, by(sarah, "hello?"))
	w.discord.Tell(m.ID, by(sarah, "status ORB-1"))
	w.quiet(1, 0)
}
