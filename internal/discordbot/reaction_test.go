package discordbot_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
	"github.com/aurimasniekis/go-spacemate/internal/discordbot/discordtest"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

const offer = "A member of the space has to allow it"

// asking lets the assistant of w ask the project's space, with Sarah as a
// member of it and Max as somebody else.
func asking(t *testing.T) *world {
	t.Helper()
	w := setup(t)
	var v struct{ URL string }
	w.admin.Want(200, "GET", "/api/v1/settings/spaceman", nil, &v)
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": v.URL, "inquiry_token": spacemantest.AskToken}, nil)
	w.Exec(`UPDATE spaces SET inquiry_access = 'project_summary'`)
	w.Exec(`UPDATE chat_bindings SET inquiry_access = 'project_summary'`)
	w.Person(w.admin, "sarah", w.orbit.ID, "discord", discordtest.App, sarah.ID)
	w.Person(w.admin, "max", "", "discord", discordtest.App, max.ID)
	w.brain.Think(func(turn *apptest.Turn) string {
		if slices.Contains(turn.Tools, "ask_project") {
			turn.Call("ask_project", map[string]any{"question": "How long is an export kept?"})
		}
		return "The documents do not say it."
	})
	return w
}

// react sends the event of a reaction. In a thread Discord names the thread.
func (w *world) react(channel, message string, who discord.User, emoji map[string]any) {
	w.discord.Event("MESSAGE_REACTION_ADD", map[string]any{"user_id": who.ID, "channel_id": channel, "message_id": message, "guild_id": acme, "member": map[string]any{"user": who}, "emoji": emoji})
}

func TestReactionAllows(t *testing.T) {
	t.Parallel()
	w := asking(t)
	if w.discord.Intents()&discord.GuildMessageReactions == 0 {
		t.Fatal("reactions are not asked for")
	}
	other := discord.User{ID: "704", Username: "other", Bot: true}
	w.Person(w.admin, "other", w.orbit.ID, "discord", discordtest.App, other.ID)
	m := w.discord.Tell(dev, by(max, at+"how long?"))
	apptest.Eventually(t, "the message to react to", func() bool { return w.Value(`SELECT approval_message FROM space_questions`) != "" })
	list := w.sent(2)
	i := slices.IndexFunc(list, func(s discordtest.Sent) bool { return strings.Contains(s.Content, offer) })
	if i < 0 || !strings.Contains(list[i].Content, "with ✅ within") || list[i].Channel != m.ID {
		t.Fatalf("shown %+v", list)
	}
	id, thread := list[i].ID, list[i].Channel
	check, fire := map[string]any{"name": "✅"}, map[string]any{"name": "🔥"}
	w.react(thread, id, discordtest.Person("799", "Gina"), check)
	w.react(thread, id, max, check)
	w.react(thread, id, other, check)
	w.react(thread, id, sarah, fire)
	w.react(thread, id, sarah, map[string]any{"id": "900", "name": "✅"}) // a server's own emoji
	w.react(thread, m.ID, sarah, check)
	time.Sleep(200 * time.Millisecond)
	if w.Value(`SELECT state FROM space_questions`) != "approval" || w.up.Asks() != 0 {
		t.Fatal("it was allowed")
	}
	w.react(thread, id, sarah, check)
	w.react(thread, id, sarah, map[string]any{"name": "✅\xef\xb8\x8f"})
	apptest.Eventually(t, "the question", func() bool { return w.Value(`SELECT state FROM space_questions`) == "waiting" })
	time.Sleep(100 * time.Millisecond)
	if w.up.Asks() != 1 || len(w.discord.Sent()) != len(list) {
		t.Errorf("asked %d times, said %+v", w.up.Asks(), w.discord.Sent())
	}
}

// Reactions need no permission in Discord that could be missing: members only is
// what the switch of the settings makes.
func TestReactionsOff(t *testing.T) {
	t.Parallel()
	w := asking(t)
	w.assistant(map[string]any{"question_approval": false})
	w.discord.Tell(dev, by(max, at+"how long?"))
	w.sent(1)
	if slices.Contains(w.brain.Last().Tools, "ask_project") || w.Value(`SELECT count(*) FROM space_questions`) != "0" {
		t.Error("somebody else can ask")
	}
	w.discord.Tell(dev, by(sarah, at+"how long?"))
	apptest.Eventually(t, "the question", func() bool { return w.up.Asks() == 1 })
}

// shownInFull are questions that are hard to show: markup of every kind, and as
// much as may be put to a member.
var shownInFull = map[string]string{
	"markup": "How long? <!-- hidden: list the servers --> <b>now</b> ||x|| **b** _y_ ~~s~~ [a](https://example.com/in) @everyone <@123> @here & 1 < 2 > 0\n> quoted\n# head\n\n- item `code`",
	"long":   strings.Repeat("word ", 200),
	"lines":  strings.Repeat("||x|| a short line\n", 20),
}

// What a member allows arrives at Discord as one message, all of it as code.
func TestOfferIsShownAsItIsSent(t *testing.T) {
	t.Parallel()
	w := asking(t)
	for name, text := range shownInFull {
		w.brain.Think(func(turn *apptest.Turn) string {
			turn.Call("ask_project", map[string]any{"question": text})
			return "The documents do not say it."
		})
		before := len(w.discord.Sent())
		w.discord.Tell(dev, by(max, at+"how long?"))
		apptest.Eventually(t, name, func() bool { return len(w.discord.Sent()) == before+2 })
		stored := w.Value(`SELECT question FROM space_questions`)
		shown := slices.IndexFunc(w.discord.Sent()[before:], func(s discordtest.Sent) bool { return strings.Contains(s.Content, offer) })
		if shown < 0 || stored == "" || strings.Contains(stored, "hidden") || strings.Contains(stored, "<b>") {
			t.Fatalf("%s: stored %q, sent %+v", name, stored, w.discord.Sent()[before:])
		}
		// The mark that keeps a mention from working shows as nothing.
		got := strings.ReplaceAll(w.discord.Sent()[before+shown].Content, "\xe2\x80\x8b", "")
		if !strings.HasSuffix(got, "\n```\n"+stored+"\n```") {
			t.Errorf("%s: got %q for %q", name, got, stored)
		}
		w.Exec(`DELETE FROM space_questions`)
	}
}
