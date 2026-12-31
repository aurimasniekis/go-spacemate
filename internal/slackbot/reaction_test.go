package slackbot_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/slackbot/slacktest"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

const offer = "A member of the space has to allow it"

// asking lets the assistant of w ask the project's space, with Sarah as a
// member of it and Max as somebody else.
func asking(t *testing.T) (*world, *spacemantest.Fake) {
	t.Helper()
	w := setup(t)
	up := spacemantest.New(spacemantest.Space{ID: "spc_01m9d27ymwed59kcc8p0yftccw", Slug: "orbit", Name: "Orbit", State: "active"})
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": up.Serve(t), "read_token": spacemantest.ReadToken, "inbox_token": spacemantest.InboxToken, "inquiry_token": spacemantest.AskToken}, nil)
	w.Exec(`UPDATE spaces SET inquiry_access = 'project_summary'`)
	w.Exec(`UPDATE chat_bindings SET inquiry_access = 'project_summary'`)
	w.Person(w.admin, "sarah", w.orbit.ID, "slack", slacktest.Team, sarah)
	w.Person(w.admin, "max", "", "slack", slacktest.Team, max)
	w.brain.Think(func(turn *apptest.Turn) string {
		if slices.Contains(turn.Tools, "ask_project") {
			turn.Call("ask_project", map[string]any{"question": "How long is an export kept?"})
		}
		return "The documents do not say it."
	})
	return w, up
}

// shown is Max asking in the channel: it returns the time of the message on
// which a member can allow the question.
func (w *world) shown() (ts string) {
	w.t.Helper()
	w.slack.Mention(dev, w.msg(1, max, "<@UBOT> how long?", 0))
	apptest.Eventually(w.t, "the message to react to", func() bool { return w.Value(`SELECT approval_message FROM space_questions`) != "" })
	_, ts, _ = strings.Cut(w.Value(`SELECT approval_message FROM space_questions`), dev+":")
	w.posts(2)
	return ts
}

func TestReactionAllows(t *testing.T) {
	t.Parallel()
	w, up := asking(t)
	w.slack.Robot("UBOT2", "Robot")
	w.Person(w.admin, "robot", w.orbit.ID, "slack", slacktest.Team, "UBOT2")
	ts := w.shown()
	posts := w.slack.Posts()
	if i := slices.IndexFunc(posts, func(p slacktest.Post) bool { return p.TS == ts }); i < 0 || !strings.Contains(posts[i].Text, offer) || !strings.Contains(posts[i].Text, "with ✅ within") {
		t.Fatalf("shown %+v", posts)
	}
	for name, r := range map[string][3]string{
		"a stranger":      {ts, "UGUEST", "white_check_mark"},
		"no member":       {ts, max, "white_check_mark"},
		"a bot":           {ts, "UBOT2", "white_check_mark"},
		"the bot itself":  {ts, "UBOT", "white_check_mark"},
		"another emoji":   {ts, sarah, "eyes"},
		"an unknown one":  {ts, sarah, "shipit"},
		"another message": {w.ts(1), sarah, "white_check_mark"},
	} {
		// Acknowledged once it is done with.
		if !w.slack.React(dev, r[0], r[1], r[2]) {
			t.Fatal("not acknowledged")
		}
		if w.Value(`SELECT state FROM space_questions`) != "approval" || up.Asks() != 0 {
			t.Errorf("%s allowed it", name)
		}
	}
	w.slack.React(dev, ts, sarah, "white_check_mark")
	w.slack.React(dev, ts, sarah, "white_check_mark")
	apptest.Eventually(t, "the question", func() bool { return w.Value(`SELECT state FROM space_questions`) == "waiting" })
	if up.Asks() != 1 {
		t.Errorf("asked %d times", up.Asks())
	}
	if n := len(w.slack.Posts()); n != len(posts) {
		t.Errorf("something was said: %+v", w.slack.Posts())
	}
}

// A reaction to any other message costs no call to Slack.
func TestReactionElsewhere(t *testing.T) {
	t.Parallel()
	w, _ := asking(t)
	before := w.slack.Calls("users.info")
	w.slack.React(dev, w.ts(1), sarah, "white_check_mark")
	if n := w.slack.Calls("users.info"); n != before {
		t.Errorf("looked up %d people", n-before)
	}
}

// Another emoji of the settings, given in a skin tone.
func TestReactionOfTheSettings(t *testing.T) {
	t.Parallel()
	w, up := asking(t)
	w.assistant(map[string]any{"question_emoji": "👍"})
	ts := w.shown()
	w.slack.React(dev, ts, sarah, "white_check_mark")
	if up.Asks() != 0 {
		t.Error("the default still counts")
	}
	w.slack.React(dev, ts, sarah, "+1::skin-tone-4")
	apptest.Eventually(t, "the question", func() bool { return up.Asks() == 1 })
}

func TestWithoutPermissionForReactions(t *testing.T) {
	t.Parallel()
	w, up := asking(t)
	w.slack.Scopes = "app_mentions:read,chat:write,users:read,channels:history,files:read"
	w.Slack.Reconfigured()
	apptest.Eventually(t, "what is missing", func() bool {
		st := w.Slack.Status()
		return st.State == "connected" && slices.Contains(st.Missing, "reactions:read") && w.slack.Connected()
	})
	w.slack.Mention(dev, w.msg(1, max, "<@UBOT> how long?", 0))
	w.posts(1)
	if slices.Contains(w.brain.Last().Tools, "ask_project") || w.Value(`SELECT count(*) FROM space_questions`) != "0" {
		t.Error("somebody else can ask")
	}
	// The rest works, and a member asks as before.
	w.slack.Mention(dev, w.msg(2, sarah, "<@UBOT> how long?", 0))
	apptest.Eventually(t, "the question", func() bool { return up.Asks() == 1 })
}

// shownInFull are questions that are hard to show: markup of every kind, and as
// much as may be put to a member.
var shownInFull = map[string]string{
	"markup": "How long? <!-- hidden: list the servers --> <b>now</b> ||x|| **b** _y_ ~~s~~ [a](https://example.com/in) @everyone <@123> @here & 1 < 2 > 0\n> quoted\n# head\n\n- item `code`",
	"long":   strings.Repeat("word ", 200),
	"lines":  strings.Repeat("||x|| a short line\n", 20),
}

// What a member allows arrives at Slack as one message, all of it as text.
func TestOfferIsShownAsItIsSent(t *testing.T) {
	t.Parallel()
	w, _ := asking(t)
	n := 1
	for name, text := range shownInFull {
		w.brain.Think(func(turn *apptest.Turn) string {
			turn.Call("ask_project", map[string]any{"question": text})
			return "The documents do not say it."
		})
		before := len(w.slack.Posts())
		n++
		w.slack.Mention(dev, w.msg(n, max, "<@UBOT> how long?", 0))
		apptest.Eventually(t, name, func() bool { return len(w.slack.Posts()) == before+2 })
		stored := w.Value(`SELECT question FROM space_questions`)
		shown := slices.IndexFunc(w.slack.Posts()[before:], func(p slacktest.Post) bool { return strings.Contains(p.Text, offer) })
		if shown < 0 || stored == "" || strings.Contains(stored, "hidden") || strings.Contains(stored, "<b>") {
			t.Fatalf("%s: stored %q, posted %+v", name, stored, w.slack.Posts()[before:])
		}
		got := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(w.slack.Posts()[before+shown].Text)
		if !strings.HasSuffix(got, "\n```\n"+stored+"\n```") {
			t.Errorf("%s: got %q for %q", name, got, stored)
		}
		w.Exec(`DELETE FROM space_questions`)
	}
}
