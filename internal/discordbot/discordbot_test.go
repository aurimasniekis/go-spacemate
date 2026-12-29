package discordbot_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/app"
	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
	"github.com/aurimasniekis/go-spacemate/internal/discordbot/discordtest"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

const (
	acme, other = "501", "502" // servers
	dev         = "601"        // a channel of acme
	lab         = "602"        // a channel of other
	forum       = "603"
	at          = "<@" + discordtest.Bot + "> "
	orbitUp     = "spc_01m9d27ymwed59kcc8p0yftccw"
)

var (
	sarah = discordtest.Person("701", "Sarah")
	max   = discordtest.Person("702", "Max")
	robot = discord.User{ID: "703", Username: "robot", Bot: true}
)

type world struct {
	*apptest.Server
	t       *testing.T
	discord *discordtest.Server
	brain   *apptest.Brain
	admin   *apptest.Client
	up      *spacemantest.Fake
	orbit   spaces.Space
	stop    func() // ends the background work
}

func setup(t *testing.T, change ...func(*discordtest.Server)) *world {
	t.Helper()
	w := &world{t: t, discord: discordtest.New(t), brain: &apptest.Brain{}, up: spacemantest.New(spacemantest.Space{ID: orbitUp, Slug: "orbit", Name: "Orbit", State: "active"})}
	w.discord.Guild(acme, "Acme")
	w.discord.Guild(other, "Other Labs")
	w.discord.Channel(dev, acme, "orbit-dev", 0, "400")
	w.discord.Channel(lab, other, "lab", 0, "")
	w.discord.Channel(forum, acme, "ideas", 15, "")
	for _, c := range change {
		c(w.discord)
	}
	w.Server = apptest.NewWith(t, func(o *app.Options) { o.Runtime, o.DiscordURL = w.brain, w.discord.URL() })
	w.admin = w.Admin()
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": w.up.Serve(t), "read_token": spacemantest.ReadToken, "inbox_token": spacemantest.InboxToken}, nil)
	w.admin.Want(201, "POST", "/api/v1/spaces", map[string]any{"upstream_id": orbitUp, "slug": "orbit", "name": "Orbit", "task_prefix": "ORB", "enabled": true,
		"participation": "channel_participants", "allow_proposals": true, "inquiry_access": "board_only", "notifications": map[string]bool{"created": true, "question": true, "approved": false, "rejected": true, "delivered": false, "completed": false}}, &w.orbit)
	for _, c := range []string{dev, lab, forum} {
		w.channel(c, map[string]any{"members_only": false})
	}
	w.assistant(nil)
	w.connect()
	t.Cleanup(func() {
		for _, private := range []string{discordtest.Token, "interaction-secret-", "signed-", "chatter"} {
			if strings.Contains(w.Logs(), private) {
				t.Errorf("%q is in the log", private)
			}
		}
		if l := w.discord.Leaked(); len(l) > 0 {
			t.Errorf("the file host saw the token: %v", l)
		}
	})
	return w
}

func (w *world) channel(id string, change map[string]any) {
	w.t.Helper()
	v := map[string]any{"platform": "discord", "installation": discordtest.App, "channel_id": id, "name": "#" + id, "space_id": w.orbit.ID, "enabled": true,
		"allow_proposals": true, "allow_foreign": false, "reply_triggers": false, "notify": true, "inquiry_access": "board_only"}
	for k, x := range change {
		v[k] = x
	}
	w.admin.Want(201, "POST", "/api/v1/channels", v, nil)
}

func (w *world) connect() {
	w.t.Helper()
	w.stop = sync.OnceFunc(w.StartJobs(context.Background()))
	w.t.Cleanup(func() { w.stop() })
	w.admin.Put(200, "/api/v1/settings/discord", map[string]any{"enabled": true, "token": discordtest.Token}, nil)
	w.connected()
}

func (w *world) connected() {
	w.t.Helper()
	apptest.Eventually(w.t, "the connection", func() bool { return w.Discord.Status().State == "connected" && w.discord.Connected() })
}

func (w *world) assistant(change map[string]any) {
	w.t.Helper()
	v := map[string]any{"enabled": true, "binary": "", "auth": "host_login", "model": "", "system_prompt": "", "timeout_seconds": 60, "max_turns": 10, "max_cost_usd": 1, "concurrency": 4,
		"max_context_chars": 60000, "max_answer_chars": 12000, "person_hourly_limit": 0, "space_hourly_limit": 0, "summarize_long_talks": true}
	for k, x := range change {
		v[k] = x
	}
	w.admin.Put(200, "/api/v1/settings/assistant", v, nil)
}

func by(who discord.User, text string) discord.Message {
	return discord.Message{Author: who, Content: text}
}

func reply(who discord.User, text string, to discord.Message) discord.Message {
	return discord.Message{Author: who, Content: text, Type: discord.Reply, Referenced: &to}
}

func (w *world) sent(n int) []discordtest.Sent {
	w.t.Helper()
	apptest.Eventually(w.t, fmt.Sprint("message ", n), func() bool { return len(w.discord.Sent()) >= n })
	return w.discord.Sent()
}

func (w *world) tasks() []board.Task {
	w.t.Helper()
	var p struct{ Items []board.Task }
	w.admin.Want(200, "GET", "/api/v1/tasks?space=orbit", nil, &p)
	return p.Items
}

func (w *world) count(table string) (n int) {
	w.t.Helper()
	if err := w.Store.Read().QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) exec(query string) {
	w.t.Helper()
	if _, err := w.Store.Write().ExecContext(w.t.Context(), query); err != nil {
		w.t.Fatal(err)
	}
}

// quiet gives the bot time to do what it must not.
func (w *world) quiet(sent, turns int) {
	w.t.Helper()
	time.Sleep(200 * time.Millisecond)
	if n := len(w.discord.Sent()); n != sent {
		w.t.Errorf("%d messages, not %d: %+v", n, sent, w.discord.Sent())
	}
	if n := len(w.brain.Turns()); n != turns {
		w.t.Errorf("the assistant was asked %d times, not %d", n, turns)
	}
}

func discussion(prompt string) (before, request string) {
	before, request, _ = strings.Cut(prompt, "The current request")
	return before, request
}

// A mention at the top of a channel starts exactly one thread, also when two
// come at once.
func TestTopLevelMention(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.discord.Say(dev, by(max, "unrelated secret chatter"))
	w.brain.Think(func(*apptest.Turn) string {
		return "**Two** tasks are open. @everyone <@702> <@&77> @here <#601>"
	})
	one := w.discord.Tell(dev, by(sarah, at+"what is open?\nsecond line"))
	two := w.discord.Tell(dev, by(max, "<@&"+discordtest.Role+"> and what is done?"))
	for _, m := range []discord.Message{one, two} {
		i := slices.IndexFunc(w.sent(2), func(s discordtest.Sent) bool { return s.Channel == m.ID })
		if i < 0 {
			t.Fatalf("no answer in the thread of %s: %+v", m.ID, w.discord.Sent())
		}
		p := w.discord.Sent()[i]
		if !strings.HasPrefix(p.Content, "<@"+m.Author.ID+"> **Two** tasks") || p.Flags != discord.NoPreviews {
			t.Errorf("answered %+v", p)
		}
		for _, bad := range []string{"@everyone", "@here", "<@702> <", "<@&", "<#"} {
			if strings.Contains(p.Content, bad) {
				t.Errorf("%q is in %q", bad, p.Content)
			}
		}
		if a := p.Mentions; a.Parse == nil || len(a.Parse) != 0 || !slices.Equal(a.Users, []string{m.Author.ID}) || a.Replied {
			t.Errorf("it may notify %+v", a)
		}
	}
	if n := w.discord.Calls("POST /threads"); n != 2 {
		t.Errorf("%d threads", n)
	}
	for _, turn := range w.brain.Turns() {
		if strings.Contains(turn.Prompt, "chatter") {
			t.Errorf("prompt: %s", turn.Prompt)
		}
	}
	var url string
	if err := w.Store.Read().QueryRow(`SELECT url FROM conversations WHERE thread_id = ?`, one.ID).Scan(&url); err != nil || url != "https://discord.com/channels/"+acme+"/"+dev+"/"+one.ID {
		t.Errorf("address %q, %v", url, err)
	}
	w.quiet(2, 2)
}

// A thread that somebody else started meanwhile is used.
func TestThreadIsThereAlready(t *testing.T) {
	t.Parallel()
	w := setup(t)
	started := make(chan struct{})
	w.brain.Think(func(*apptest.Turn) string { <-started; return "Here." })
	w.discord.Fail("POST /threads", http.StatusBadRequest, discord.ThreadExists, 1)
	m := w.discord.Tell(dev, by(sarah, at+"hello"))
	apptest.Eventually(t, "the request", func() bool { return len(w.brain.Turns()) == 1 })
	w.discord.Channel(m.ID, acme, "made by Max", 11, dev)
	close(started)
	if p := w.sent(1)[0]; p.Channel != m.ID {
		t.Errorf("answered %+v", p)
	}
	w.quiet(1, 1)
}

// A mention in a thread reads all of it, and a second one is the same
// conversation.
func TestThread(t *testing.T) {
	t.Parallel()
	w := setup(t)
	before := w.discord.Say(dev, by(max, "As I said: phones only"))
	first := w.discord.Say(dev, reply(max, "The panel is cut off, see <#"+lab+"> and ask <@701>", before))
	w.discord.Channel(first.ID, acme, "panel", 11, dev)
	w.discord.Say(first.ID, discord.Message{Author: max, Type: discord.ThreadStarter, Referenced: &first})
	for i := range 230 {
		w.discord.Say(first.ID, by(sarah, fmt.Sprintf("remark %d.", i)))
	}
	w.brain.Think(func(*apptest.Turn) string { return "It is known.\n\n" + strings.Repeat("Long. ", 500) })
	w.discord.Tell(first.ID, by(sarah, at+"is this known?"))
	if p := w.sent(2)[0]; p.Channel != first.ID || !strings.HasPrefix(p.Content, "<@701> It is known.") {
		t.Errorf("answered %+v", p)
	}
	got, request := discussion(w.brain.Last().Prompt)
	for _, want := range []string{"phones only", "The panel is cut off, see #channel and ask", `"author":"Max"`, "remark 0.", "remark 229."} {
		if !strings.Contains(got, want) {
			t.Errorf("without %q", want)
		}
	}
	if strings.Contains(got, "is this known") || strings.Contains(got+request, "Part of the discussion is missing") || !slices.Contains(w.brain.Last().Tools, "create_task_proposal") {
		t.Errorf("request %s, tools %v", request, w.brain.Last().Tools)
	}
	// An ordinary reply asks for nothing.
	w.discord.Tell(first.ID, by(sarah, "thanks! can you also list the tasks?"))
	w.quiet(2, 1)
	w.discord.Tell(first.ID, by(max, at+"and now?"))
	w.sent(4)
	if n := w.count("conversations"); n != 1 {
		t.Errorf("%d conversations", n)
	}
	// Both parts of the answer are one message, under one ID.
	got, _ = discussion(w.brain.Last().Prompt)
	if strings.Count(got, `"kind":"you"`) != 1 || strings.Count(got, "Long.") != 500 {
		t.Errorf("the bot sees %d answers with %d words", strings.Count(got, `"kind":"you"`), strings.Count(got, "Long."))
	}
	var n int
	if err := w.Store.Read().QueryRow(`SELECT count(*) FROM conversation_messages WHERE author_kind = 'assistant'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d answers are stored, %v", n, err)
	}
}

// A post of a forum is a thread whose first message is in it.
func TestForum(t *testing.T) {
	t.Parallel()
	w := setup(t)
	id := w.discord.Next()
	w.discord.Channel(id, acme, "Dark mode", 11, forum)
	first := by(max, "We need a dark mode")
	first.ID = id
	w.discord.Say(id, first)
	w.brain.Think(func(t *apptest.Turn) string { return "Proposed " + t.Propose("Dark mode", "") })
	w.discord.Tell(id, by(sarah, at+"make a task of this"))
	if p := w.sent(1)[0]; p.Channel != id || !strings.Contains(p.Content, "/spaces/orbit/tasks/ORB-1") {
		t.Errorf("answered %+v", p)
	}
	if got, _ := discussion(w.brain.Last().Prompt); !strings.Contains(got, "We need a dark mode") {
		t.Errorf("prompt: %s", got)
	}
	list := w.tasks()
	if len(list) != 1 || list[0].Source != "discord" || list[0].RequesterName != "Sarah" || !strings.HasPrefix(list[0].SourceURL, "https://discord.com/channels/"+acme+"/"+id+"/") {
		t.Errorf("tasks: %+v", list)
	}
}

// What is not for the bot leaves no trace.
func TestNotForTheBot(t *testing.T) {
	t.Parallel()
	w := setup(t)
	tables := []string{"invocations", "conversations", "conversation_messages", "external_identities", "chat_bindings", "outgoing_messages", "files"}
	was := map[string]int{}
	for _, n := range tables {
		was[n] = w.count(n)
	}
	logs := len(w.Logs())
	own := w.discord.Say(dev, by(discord.User{ID: discordtest.Bot, Bot: true}, "an answer"))
	hook, system, ping := by(discord.User{ID: "704", Username: "hook"}, at+"chatter of a hook"), by(sarah, at+"chatter"), reply(sarah, "chatter to the bot", own)
	hook.WebhookID, system.Type, ping.Mentions = "704", 7, []discord.User{{ID: discordtest.Bot}}
	quoted := by(sarah, "chatter about `"+at+"`")
	for _, m := range []discord.Message{by(sarah, "just chatter"), by(robot, at+"chatter"), by(discord.User{ID: discordtest.Bot, Bot: true}, at+"chatter"), hook, system, ping, by(sarah, "@everyone chatter"), by(sarah, "<@&77> chatter")} {
		w.discord.Tell(dev, m)
	}
	quoted.ID, quoted.ChannelID, quoted.GuildID = w.discord.Next(), dev, acme
	w.discord.Event("MESSAGE_CREATE", quoted) // Discord does not count a mention in code
	edited := by(sarah, at+"edited chatter")
	edited.ID, edited.ChannelID, edited.GuildID = w.discord.Next(), dev, acme
	w.discord.Event("MESSAGE_UPDATE", edited)
	w.discord.Event("MESSAGE_DELETE", map[string]string{"id": edited.ID})
	w.discord.Event("GUILD_CREATE", map[string]string{"id": acme})
	w.discord.Event("INTERACTION_CREATE", map[string]any{"id": "1", "type": 3, "token": "x", "data": map[string]any{"name": "spacemate"}})
	w.quiet(0, 0)
	for _, n := range tables {
		if got := w.count(n); got != was[n] {
			t.Errorf("%s has %d rows, not %d", n, got, was[n])
		}
	}
	for l := range strings.Lines(w.Logs()[logs:]) {
		if strings.Contains(strings.ToLower(l), "discord") {
			t.Errorf("logged: %s", l)
		}
	}
}

// With the setting of the channel a reply to the bot is a request.
func TestReplyTriggers(t *testing.T) {
	t.Parallel()
	w := setup(t, func(d *discordtest.Server) { d.Channel("604", other, "replies", 0, "") })
	w.channel("604", map[string]any{"reply_triggers": true, "members_only": false})
	own := w.discord.Say("604", by(discord.User{ID: discordtest.Bot, Bot: true}, "ORB-7 is open"))
	w.discord.Tell("604", reply(sarah, "since when?", own))
	w.sent(1)
	if got, request := discussion(w.brain.Last().Prompt); !strings.Contains(got, "ORB-7 is open") || !strings.Contains(request, "since when?") {
		t.Errorf("prompt: %s", w.brain.Last().Prompt)
	}
	w.discord.Tell("604", reply(sarah, "chatter to Max", w.discord.Say("604", by(max, "hm"))))
	w.quiet(1, 1)
}

// Without the Message Content Intent the bot answers, and knows that it does not
// see the thread.
func TestWithoutContent(t *testing.T) {
	t.Parallel()
	w := setup(t, func(d *discordtest.Server) { d.Reads(false) })
	if st := w.Discord.Status(); !slices.Equal(st.Missing, []string{"Message Content Intent"}) || w.discord.Intents()&discord.MessageContent != 0 {
		t.Errorf("%+v, intents %d", st, w.discord.Intents())
	}
	first := w.discord.Say(dev, by(max, "secret chatter"))
	w.discord.Channel(first.ID, acme, "panel", 11, dev)
	w.discord.Say(first.ID, by(max, "more"))
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("It", "") })
	w.discord.Tell(first.ID, by(sarah, at+"make a task of this"))
	w.sent(1)
	turn := w.brain.Last()
	if !strings.Contains(turn.Prompt, "Part of the discussion is missing") || !strings.Contains(turn.Prompt, "make a task of this") || slices.Contains(turn.Tools, "create_task_proposal") || len(w.tasks()) != 0 {
		t.Errorf("tools %v, prompt %s", turn.Tools, turn.Prompt)
	}
	// A request that needs no discussion is not hindered.
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Dark mode", "") })
	w.discord.Tell(dev, by(sarah, at+"propose a dark mode"))
	w.sent(2)
	if len(w.tasks()) != 1 {
		t.Errorf("tasks: %+v", w.tasks())
	}
	// The shortcut brings its message along.
	w.discord.Shortcut(dev, sarah, w.discord.Say(dev, by(max, "The login fails")))
	w.sent(3)
	if turn := w.brain.Last(); !strings.Contains(turn.Prompt, "The login fails") || len(w.tasks()) != 2 {
		t.Errorf("prompt %s", turn.Prompt)
	}
	// Once it is on, the old session is of no use: it has the old intents.
	w.discord.Reads(true)
	for _, on := range []bool{false, true} {
		w.admin.Put(200, "/api/v1/settings/discord", map[string]any{"enabled": on}, nil)
	}
	apptest.Eventually(t, "the connection with the intent", func() bool {
		return w.Discord.Status().State == "connected" && len(w.Discord.Status().Missing) == 0 && w.discord.Intents() == 37377
	})
}

// One bot serves several servers. A channel that somebody connects is for the
// members of the space until a manager opens it.
func TestTwoServers(t *testing.T) {
	t.Parallel()
	w := setup(t, func(d *discordtest.Server) { d.Channel("605", other, "orbit-dev", 0, "") })
	w.brain.Think(func(*apptest.Turn) string { return "Hello." })
	w.discord.Tell(dev, by(sarah, at+"hi"))
	w.discord.Tell(lab, by(sarah, at+"hi"))
	w.sent(2)
	if n := w.count("external_identities"); n != 1 {
		t.Errorf("Sarah is %d people", n)
	}
	w.discord.Tell("605", by(sarah, at+"hi"))
	if p := w.sent(3)[2]; !strings.Contains(p.Content, "not connected to a space") {
		t.Errorf("before it is connected: %q", p.Content)
	}
	var list struct{ Items []spaces.Binding }
	w.admin.Want(200, "GET", "/api/v1/channels", nil, &list)
	i := slices.IndexFunc(list.Items, func(b spaces.Binding) bool { return b.ChannelID == "605" })
	if i < 0 || list.Items[i].Name != "#orbit-dev (Other Labs)" {
		t.Fatalf("discovered: %+v", list.Items)
	}
	b := map[string]any{"platform": "discord", "installation": discordtest.App, "channel_id": "605", "name": list.Items[i].Name, "space_id": w.orbit.ID, "enabled": true,
		"allow_proposals": true, "allow_foreign": false, "reply_triggers": false, "notify": true, "inquiry_access": "board_only"}
	w.admin.Put(200, "/api/v1/channels/"+list.Items[i].ID, b, &list.Items[i])
	w.discord.Tell("605", by(sarah, at+"hi"))
	if p := w.sent(4)[3]; !strings.Contains(p.Content, "cannot use SpaceMate in this channel") {
		t.Errorf("somebody from outside got %q", p.Content)
	}
	b["members_only"] = false
	w.admin.Put(200, "/api/v1/channels/"+list.Items[i].ID, b, nil)
	w.discord.Tell("605", by(sarah, at+"hi"))
	if p := w.sent(5)[4]; !strings.Contains(p.Content, "Hello.") {
		t.Errorf("once it is open: %q", p.Content)
	}
}

func (w *world) link(who discord.User) {
	w.t.Helper()
	var u struct{ ID string }
	w.admin.Want(201, "POST", "/api/v1/users", map[string]any{"username": who.Username, "roles": []string{"viewer"}, "password": apptest.AdminPassword}, &u)
	w.admin.Want(204, "PUT", "/api/v1/spaces/"+w.orbit.ID+"/members/"+u.ID, map[string]string{"role": "contributor"}, nil)
	var code struct{ Code string }
	w.SignIn(who.Username, apptest.AdminPassword).Want(200, "POST", "/api/v1/me/chat-accounts/codes", nil, &code)
	n := len(w.discord.Sent())
	w.discord.Channel(discordtest.Direct(who.ID), "", "", 1, "")
	w.discord.Tell(discordtest.Direct(who.ID), by(who, "link "+code.Code))
	if p := w.sent(n + 1)[n]; !strings.Contains(p.Content, "now linked") {
		w.t.Fatalf("link: %q", p.Content)
	}
}

func TestDirectMessage(t *testing.T) {
	t.Parallel()
	w := setup(t)
	d := discordtest.Direct(sarah.ID)
	w.discord.Channel(d, "", "", 1, "")
	w.discord.Tell(d, by(sarah, "hi"))
	if p := w.sent(1)[0]; p.Channel != d || !strings.Contains(p.Content, "do not know who you are") || strings.HasPrefix(p.Content, "<@") {
		t.Fatalf("an unknown person got %+v", p)
	}
	w.link(sarah)
	w.brain.Think(func(*apptest.Turn) string { return "Hello." })
	forwarded := by(sarah, "")
	forwarded.Forwarded = append(forwarded.Forwarded, struct {
		Message discord.Message `json:"message"`
	}{by(discord.User{}, "The build <:sad:12> is red")})
	w.discord.Tell(d, forwarded)
	if p := w.sent(3)[2]; p.Content != "Hello." || len(p.Mentions.Users) != 0 {
		t.Errorf("answered %+v", p)
	}
	if before, request := discussion(w.brain.Last().Prompt); !strings.Contains(before, `"text":"hi"`) || !strings.Contains(request, "Forwarded: The build :sad: is red") {
		t.Errorf("prompt: %s", w.brain.Last().Prompt)
	}
	// The command works there too.
	w.discord.Slash(d, sarah, "mine", "")
	if p := w.sent(4)[3]; p.Via != "answer" || !strings.Contains(p.Content, "not requested anything") {
		t.Errorf("mine: %+v", p)
	}
}

func TestCommandsAndShortcut(t *testing.T) {
	t.Parallel()
	w := setup(t)
	names := []string{}
	for _, c := range w.discord.Commands() {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, []string{"spacemate", "Create a task"}) {
		t.Errorf("declared %v", names)
	}
	token := w.discord.Slash(dev, sarah, "task Dark mode", "")
	if p := w.sent(1)[0]; p.Via != "answer" || !strings.Contains(p.Content, "ORB-1") || !w.discord.Deferred(token) {
		t.Errorf("task: %+v, said to be private: %v", p, w.discord.Deferred(token))
	}
	w.discord.Slash(dev, max, "status ORB-1", "")
	if p := w.sent(2)[1]; p.Via != "answer" || !strings.Contains(p.Content, "State: proposed") {
		t.Errorf("status: %+v", p)
	}
	if len(w.brain.Turns()) != 0 {
		t.Error("a command asked the model")
	}
	first := w.discord.Say(dev, by(max, "Login fails for me"))
	w.discord.Channel(first.ID, acme, "login", 11, dev)
	second := w.discord.Say(first.ID, by(max, "Since yesterday"))
	w.discord.Say(first.ID, by(max, "never mind this one"))
	w.brain.Think(func(t *apptest.Turn) string {
		return t.Propose("Fix the login", "") + " " + strings.Repeat("word ", 600)
	})
	w.discord.Shortcut(first.ID, sarah, second)
	list := w.sent(4)
	if a, b := list[2], list[3]; a.Via != "answer" || b.Via != "follow" || b.Flags&discord.Ephemeral == 0 {
		t.Errorf("shortcut: %+v, %+v", a, b)
	}
	if p := w.brain.Last().Prompt; len(w.tasks()) != 2 || !strings.Contains(p, "Login fails") || !strings.Contains(p, "Since yesterday") || strings.Contains(p, "never mind") {
		t.Errorf("%d tasks, prompt %s", len(w.tasks()), p)
	}
	// Nobody else hears of the question about it.
	task := w.tasks()[slices.IndexFunc(w.tasks(), func(x board.Task) bool { return x.Key == "ORB-1" })]
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/question", map[string]any{"revision": task.Revision, "version": task.Version, "comment": "How dark?"}, nil)
	if p := w.sent(5)[4]; p.Via != "post" || p.Channel != discordtest.Direct(sarah.ID) || !strings.Contains(p.Content, "How dark?") {
		t.Errorf("the question: %+v", p)
	}
}

// Discord takes the answer to a command for 15 minutes.
func TestLateCommand(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.discord.Slash(dev, sarah, "help", discordtest.ID(time.Now().Add(-16*time.Minute), 1))
	if p := w.sent(1)[0]; p.Via != "post" || p.Channel != discordtest.Direct(sarah.ID) || !strings.Contains(p.Content, "I answer questions") {
		t.Errorf("answered %+v", p)
	}
	// Refused before that, although it is not new any more.
	w.discord.Fail("PATCH /@original", http.StatusNotFound, 10015, 1)
	w.discord.Slash(dev, max, "help", discordtest.ID(time.Now().Add(-5*time.Minute), 2))
	if p := w.sent(2)[1]; p.Via != "post" || p.Channel != discordtest.Direct(max.ID) {
		t.Errorf("answered %+v", p)
	}
}

// The answer to a command may be there before Discord heard that the command
// arrived.
func TestFastCommand(t *testing.T) {
	t.Parallel()
	w := setup(t)
	release := w.discord.Hold()
	defer release()
	w.discord.Slash(dev, sarah, "help", "")
	apptest.Eventually(t, "an answer that is too early", func() bool { return w.discord.Calls("PATCH /@original") > 0 })
	release()
	if p := w.sent(1)[0]; p.Via != "answer" {
		t.Errorf("answered %+v", p)
	}
	w.quiet(1, 0)
}

// Without the permission the bot says what is missing, and not the answer.
func TestNoThreads(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.brain.Think(func(*apptest.Turn) string { return "the answer" })
	w.discord.Fail("POST /threads", http.StatusForbidden, discord.NoPermission, 1)
	m := w.discord.Tell(dev, by(sarah, at+"hi"))
	p := w.sent(1)[0]
	if p.Channel != dev || p.Reply == nil || p.Reply.MessageID != m.ID || !strings.Contains(p.Content, "Create Public Threads") || strings.Contains(p.Content, "the answer") {
		t.Errorf("answered %+v", p)
	}
	apptest.Eventually(t, "the failure", func() bool { return w.count("outgoing_messages WHERE state = 'failed'") == 1 })
	w.quiet(1, 1)
}

// A long answer arrives in order, and a failure in the middle repeats nothing.
func TestLongAnswer(t *testing.T) {
	t.Parallel()
	w := setup(t)
	var b strings.Builder
	for i := range 120 {
		fmt.Fprintf(&b, "Paragraph %d has some words in it so that it is long.\n\n", i)
	}
	b.WriteString("```go\n")
	for i := range 130 {
		fmt.Fprintf(&b, "\tfmt.Println(\"line %d\")\n", i)
	}
	b.WriteString("```\n\nThe end.")
	w.brain.Think(func(*apptest.Turn) string { return b.String() })
	third := make(chan struct{})
	go func() {
		defer close(third)
		apptest.Eventually(t, "two parts", func() bool { return len(w.discord.Sent()) >= 2 })
	}()
	w.discord.Limit("POST /messages", 0.2)
	w.discord.Tell(dev, by(sarah, at+"tell me all"))
	<-third
	w.discord.Fail("POST /messages", http.StatusServiceUnavailable, 0, 1)
	apptest.Eventually(t, "the end", func() bool {
		l := w.discord.Sent()
		return len(l) > 0 && strings.HasSuffix(l[len(l)-1].Content, "The end.")
	})
	list, all := w.discord.Sent(), ""
	for i, p := range list {
		if strings.Count(p.Content, "```")%2 != 0 || len([]rune(p.Content)) > 2000 {
			t.Errorf("part %d: %q", i, p.Content)
		}
		all += p.Content + "\n"
	}
	at := 0
	for i := range 120 {
		want := fmt.Sprintf("Paragraph %d has", i)
		if j := strings.Index(all, want); j < at || strings.Count(all, want) != 1 {
			t.Fatalf("%q is at %d, %d times", want, j, strings.Count(all, want))
		} else {
			at = j
		}
	}
	for i := range 130 {
		if n := strings.Count(all, fmt.Sprintf("\"line %d\"", i)); n != 1 {
			t.Errorf("line %d is there %d times", i, n)
		}
	}
}

func TestReleaseIsPostedOnce(t *testing.T) {
	t.Parallel()
	for _, moved := range []bool{false, true} {
		t.Run(fmt.Sprint("the channel moved: ", moved), func(t *testing.T) {
			t.Parallel()
			w := setup(t)
			w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Repair the export", "") })
			m := w.discord.Tell(dev, by(sarah, at+"repair the export"))
			w.sent(1)
			task := w.tasks()[0]
			w.admin.Want(200, "POST", "/api/v1/tasks/"+task.ID+"/approval", map[string]any{"revision": task.Revision, "version": task.Version, "priority": "normal"}, nil)
			var d board.Detail
			apptest.Eventually(t, "the delivery", func() bool {
				w.Board.Wake()
				w.admin.Want(200, "GET", "/api/v1/tasks/"+task.ID, nil, &d)
				return d.State == "in_spaceman"
			})
			w.up.Triage(d.Submitted.CorrelationID, "done", "", "done")
			w.up.Result(d.Submitted.CorrelationID, "Fixed.")
			if err := w.Board.Follow(t.Context()); err != nil {
				t.Fatal(err)
			}
			var place board.Place
			w.admin.Want(200, "GET", "/api/v1/tasks/"+task.ID+"/releases", nil, &place)
			if place.Where != "The thread in #orbit-dev (Acme) in Discord. Everybody there can read it." {
				t.Errorf("it goes to %q", place.Where)
			}
			want := "posted"
			if moved {
				want = "not_posted"
				w.discord.Fail("POST /messages", http.StatusTooManyRequests, 0, -1)
			}
			w.admin.Want(200, "POST", "/api/v1/tasks/"+task.ID+"/releases", map[string]any{"text": "It works.", "after": 0, "place": place.ID}, nil)
			if moved {
				apptest.Eventually(t, "the first try", func() bool {
					return w.count("task_releases WHERE state = 'waiting'") == 1 && w.count("outgoing_messages WHERE attempts > 0 AND kind = 'notice' AND state = 'pending'") == 1
				})
				w.exec(`UPDATE chat_bindings SET notify = 0`)
				w.discord.Fail("POST /messages", 0, 0, 0)
			}
			apptest.Eventually(t, "the release is "+want, func() bool { return w.count("task_releases WHERE state = '"+want+"'") == 1 })
			list := w.discord.Sent()
			if moved && len(list) != 1 || !moved && (len(list) != 2 || list[1].Channel != m.ID || !strings.Contains(list[1].Content, "It works.")) {
				t.Errorf("posted %+v", list)
			}
		})
	}
}
