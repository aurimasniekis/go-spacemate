package telegrambot_test

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/telegram/bot"
	"github.com/aurimasniekis/go-x/telegram/bot/bottest"

	"github.com/aurimasniekis/go-spacemate/internal/app"
	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

const group = -1001234567890

type world struct {
	*apptest.Server
	t     *testing.T
	tg    *bottest.Server
	brain *apptest.Brain
	admin *apptest.Client
	orbit spaces.Space
	n     int64
}

func space(slug, prefix, up string) map[string]any {
	return map[string]any{"upstream_id": up, "slug": slug, "name": strings.ToUpper(slug[:1]) + slug[1:], "task_prefix": prefix, "enabled": true, "participation": "channel_participants", "allow_proposals": true,
		"inquiry_access": "board_only", "notifications": map[string]bool{"created": true, "question": true, "approved": true, "rejected": true, "delivered": false, "completed": true}}
}

// setup starts a world. A front stands before the Bot API, for what the
// stand-in does not know.
func setup(t *testing.T, channel map[string]any, front ...func(*bottest.Server) string) *world {
	t.Helper()
	w := &world{t: t, tg: bottest.New(t, bottest.WithLimits(bottest.Limits{Disabled: true}), bottest.WithBot(bot.User{ID: 4242, IsBot: true, FirstName: "SpaceMate", Username: "spacemate_bot"})), brain: &apptest.Brain{}, n: 100}
	url := w.tg.URL()
	for _, f := range front {
		url = f(w.tg)
	}
	w.Server = apptest.NewWith(t, func(o *app.Options) { o.Runtime, o.TelegramURL = w.brain, url })
	w.admin = w.Admin()
	w.admin.Want(201, "POST", "/api/v1/spaces", space("orbit", "ORB", "spc_01m9d27ymwed59kcc8p0yftccw"), &w.orbit)
	c := map[string]any{"platform": "telegram", "installation": "4242", "channel_id": strconv.Itoa(group), "name": "Orbit people", "space_id": w.orbit.ID, "enabled": true,
		"allow_proposals": true, "allow_foreign": false, "reply_triggers": true, "notify": true, "inquiry_access": "board_only"}
	for k, v := range channel {
		c[k] = v
	}
	w.admin.Want(201, "POST", "/api/v1/channels", c, nil)
	w.admin.Put(200, "/api/v1/settings/assistant", map[string]any{"enabled": true, "binary": "", "auth": "host_login", "model": "", "system_prompt": "", "timeout_seconds": 60, "max_turns": 10, "max_cost_usd": 1,
		"concurrency": 4, "max_context_chars": 60000, "max_answer_chars": 12000, "person_hourly_limit": 0, "space_hourly_limit": 0, "summarize_long_talks": true}, nil)
	w.admin.Put(200, "/api/v1/settings/telegram", map[string]any{"enabled": true, "token": w.tg.Token()}, nil)
	w.Work()
	t.Cleanup(func() {
		if strings.Contains(w.Logs(), w.tg.Token()) {
			t.Error("the token is in the log")
		}
	})
	return w
}

func user(id int64, name string) *bot.User { return &bot.User{ID: id, FirstName: name} }

func (w *world) message(from *bot.User, chat int64, text string, entities ...bot.MessageEntity) *bot.Message {
	w.n++
	c := bot.Chat{ID: chat, Type: "private", FirstName: from.FirstName}
	if chat < 0 {
		c = bot.Chat{ID: chat, Type: "supergroup", Title: "Orbit people"}
	}
	if strings.HasPrefix(text, "/") {
		word, _, _ := strings.Cut(text, " ")
		entities = append(entities, bot.MessageEntity{Type: "bot_command", Length: len(word)})
	}
	if i := strings.Index(text, "@"); i >= 0 && !strings.HasPrefix(text, "/") {
		word, _, _ := strings.Cut(text[i:], " ")
		entities = append(entities, bot.MessageEntity{Type: "mention", Offset: len([]rune(text[:i])), Length: len(word)})
	}
	return &bot.Message{MessageID: w.n, From: from, Date: time.Now().Unix(), Chat: c, Text: text, Entities: entities}
}

func (w *world) push(m *bot.Message) *bot.Message {
	w.tg.Know(*m)
	w.tg.PushUpdate(bot.Update{Message: m})
	return m
}

func (w *world) said(chat int64, n int) bot.Message {
	w.t.Helper()
	apptest.Eventually(w.t, fmt.Sprintf("message %d in %d", n, chat), func() bool { return len(w.tg.Messages(chat)) >= n })
	return w.tg.Messages(chat)[n-1]
}

func (w *world) tasks() []board.Task {
	var p struct{ Items []board.Task }
	w.admin.Want(200, "GET", "/api/v1/tasks?space=orbit", nil, &p)
	return p.Items
}

func TestGroup(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	ann, ben := user(1, "Ann"), user(2, "Ben")
	w.push(w.message(ben, group, "this is between us"))
	w.push(w.message(ben, group, "ask @other_bot about it"))
	w.push(w.message(ben, group, "/help@other_bot"))
	w.brain.Think(func(t *apptest.Turn) string {
		return "**Fine**, see " + t.Propose("Dark mode", "Ben wants it too.")
	})
	broken := w.message(ben, group, "The page is too bright")
	m := w.message(ann, group, "🙂 @spacemate_bot propose a fix")
	m.ReplyToMessage = broken
	m.Entities = []bot.MessageEntity{{Type: "mention", Offset: 3, Length: 14}} // the smiley counts twice
	w.push(m)
	got := w.said(group, 1)
	if got.ReplyToMessage == nil || got.ReplyToMessage.MessageID != m.MessageID || !strings.HasPrefix(got.Text, "Fine, see ORB-1") || !slices.ContainsFunc(got.Entities, func(e bot.MessageEntity) bool { return e.Type == "bold" }) {
		t.Errorf("answered %+v", got)
	}
	p := w.brain.Last().Prompt
	if !strings.Contains(p, "too bright") || strings.Contains(p, "between us") || !strings.Contains(p, "🙂  propose a fix") {
		t.Errorf("prompt: %s", p)
	}
	if list := w.tasks(); len(list) != 1 || list[0].RequesterName != "Ann" || list[0].SourceURL != fmt.Sprintf("https://t.me/c/1234567890/%d", m.MessageID) {
		t.Errorf("tasks: %+v", list)
	}
	// A reply to the bot counts here, and Telegram delivers updates again.
	w.brain.Think(func(*apptest.Turn) string { return "You are welcome." })
	r := w.message(ben, group, "thanks")
	r.ReplyToMessage = &got
	w.push(r)
	w.tg.PushUpdate(bot.Update{Message: r})
	w.said(group, 2)
	if before, _, _ := strings.Cut(w.brain.Last().Prompt, "The current request"); !strings.Contains(before, "propose a fix") || !strings.Contains(before, `"kind":"you"`) {
		t.Errorf("the conversation is lost: %s", before)
	}
	// What a reviewer decides arrives in the group, addressed to Ann.
	task := w.tasks()[0]
	w.admin.Want(200, "POST", "/api/v1/tasks/ORB-1/question", map[string]any{"revision": task.Revision, "version": task.Version, "comment": "Which page?"}, nil)
	if q := w.said(group, 3); !strings.HasPrefix(q.Text, "Ann: A question about ORB-1") || q.Entities[0].Type != "text_mention" || q.Entities[0].User.ID != 1 {
		t.Errorf("the question: %+v", q)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(w.tg.Messages(group)); n != 3 {
		t.Errorf("%d messages", n)
	}
}

func TestMentionsOnly(t *testing.T) {
	t.Parallel()
	w := setup(t, map[string]any{"reply_triggers": false})
	w.push(w.message(user(1, "Ann"), group, "/tasks"))
	got := w.said(group, 1)
	r := w.message(user(2, "Ben"), group, "and now?")
	r.ReplyToMessage = &got
	w.push(r)
	w.push(w.message(user(1, "Ann"), group, "/mine@spacemate_bot"))
	if m := w.said(group, 2); !strings.Contains(m.Text, "not requested anything") {
		t.Errorf("the reply was answered: %q", m.Text)
	}
	if len(w.brain.Turns()) != 0 {
		t.Error("the model was asked")
	}
}

func TestTopics(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	var foreman spaces.Space
	w.admin.Want(201, "POST", "/api/v1/spaces", space("foreman", "FOR", "spc_01m9d27ymwed59kcc8p0yftccx"), &foreman)
	w.admin.Want(201, "POST", "/api/v1/channels", map[string]any{"platform": "telegram", "installation": "4242", "channel_id": strconv.Itoa(group), "topic_id": "7", "name": "Foreman topic", "space_id": foreman.ID,
		"enabled": true, "allow_proposals": true, "allow_foreign": false, "reply_triggers": true, "notify": true, "inquiry_access": "board_only"}, nil)
	m := w.message(user(1, "Ann"), group, "/task For the other project")
	m.IsTopicMessage, m.MessageThreadID = true, 7
	w.push(m)
	w.push(w.message(user(1, "Ann"), group, "/task For orbit"))
	w.said(group, 2)
	var list struct{ Items []board.Task }
	w.admin.Want(200, "GET", "/api/v1/tasks", nil, &list)
	got := map[string]string{}
	for _, x := range list.Items {
		got[x.Key] = x.Title
	}
	if got["FOR-1"] != "For the other project" || got["ORB-1"] != "For orbit" {
		t.Errorf("%v", got)
	}
	for _, x := range w.tg.Messages(group) {
		if strings.Contains(x.Text, "FOR-1") != (x.MessageThreadID == 7) {
			t.Errorf("in topic %d: %s", x.MessageThreadID, x.Text)
		}
	}
}

func TestPrivateChat(t *testing.T) {
	t.Parallel()
	w := setup(t, nil)
	ann := user(1, "Ann")
	var foreman spaces.Space
	w.admin.Want(201, "POST", "/api/v1/spaces", space("foreman", "FOR", "spc_01m9d27ymwed59kcc8p0yftccx"), &foreman)
	var u struct{ ID string }
	w.admin.Want(201, "POST", "/api/v1/users", map[string]any{"username": "ann", "roles": []string{"viewer"}, "password": apptest.AdminPassword}, &u)
	for _, s := range []string{w.orbit.ID, foreman.ID} {
		w.admin.Want(204, "PUT", "/api/v1/spaces/"+s+"/members/"+u.ID, map[string]string{"role": "contributor"}, nil)
	}
	var code struct{ Code string }
	w.SignIn("ann", apptest.AdminPassword).Want(200, "POST", "/api/v1/me/chat-accounts/codes", nil, &code)
	w.push(w.message(user(3, "Eve"), 3, "/tasks"))
	if m := w.said(3, 1); !strings.Contains(m.Text, "do not know who you are") {
		t.Errorf("a stranger got %q", m.Text)
	}
	w.push(w.message(ann, 1, "/link "+code.Code))
	w.said(1, 1)
	w.push(w.message(user(3, "Eve"), 3, "/link "+code.Code))
	if m := w.said(3, 2); !strings.Contains(m.Text, "wrong or too old") {
		t.Errorf("a used code: %q", m.Text)
	}
	w.push(w.message(ann, 1, "/task Something"))
	if m := w.said(1, 2); !strings.Contains(m.Text, "Which space") {
		t.Errorf("without a space: %q", m.Text)
	}
	w.push(w.message(ann, 1, "/spaces"))
	m := w.said(1, 3)
	keys := w.tg.Keyboard(1, m.MessageID)
	if keys == nil || len(keys.InlineKeyboard) != 2 || !slices.ContainsFunc(keys.InlineKeyboard, func(r []bot.InlineKeyboardButton) bool { return r[0].CallbackData == "space:foreman" }) {
		t.Fatalf("buttons: %+v", keys)
	}
	w.tg.PushUpdate(bot.Update{CallbackQuery: &bot.CallbackQuery{ID: "tap1", From: *ann, Message: &m, Data: "space:foreman"}})
	if m := w.said(1, 4); !strings.Contains(m.Text, "now about Foreman") {
		t.Errorf("chose: %q", m.Text)
	}
	w.push(w.message(ann, 1, "/task Something"))
	if m := w.said(1, 5); !strings.Contains(m.Text, "FOR-1") {
		t.Errorf("proposed: %q", m.Text)
	}
	apptest.Eventually(t, "the answered tap", func() bool { return len(w.tg.CallbackAnswers()) == 1 })
	// A request can be stopped, and a new conversation forgets the old one.
	w.brain.Think(func(t *apptest.Turn) string { <-t.Done(); return "" })
	w.push(w.message(ann, 1, "a hard question"))
	apptest.Eventually(t, "the question", func() bool { return len(w.brain.Turns()) == 1 })
	w.push(w.message(ann, 1, "/cancel"))
	if m := w.said(1, 6); m.Text != "Stopped." {
		t.Errorf("cancel: %q", m.Text)
	}
	w.brain.Think(func(*apptest.Turn) string { return strings.Repeat("long line of an answer\n\n", 300) })
	w.push(w.message(ann, 1, "/new an easy question"))
	w.said(1, 8) // too long for one message
	if p := w.brain.Last().Prompt; strings.Contains(p, "hard question") || !strings.Contains(p, "easy question") {
		t.Errorf("prompt: %s", p)
	}
	w.tg.Block(1)
	w.push(w.message(ann, 1, "/help"))
	apptest.Eventually(t, "giving up on a blocked chat", func() bool {
		var n int
		return w.Store.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM outgoing_messages WHERE state = 'failed'`).Scan(&n) == nil && n == 1
	})
}
