package telegrambot_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/aurimasniekis/go-x/telegram/bot"
	"github.com/aurimasniekis/go-x/telegram/bot/bottest"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

const offer = "A member of the space has to allow it"

type reactionType struct{ Emoji string }

// front adds reactions and getChatMember to the stand-in.
type front struct {
	mu        sync.Mutex
	status    string // of the bot in the group
	reactions map[int64]any
	signs     map[int64]string // the reaction of the bot on a message
}

// sign is the reaction the bot has on a message.
func (f *front) sign(message int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.signs[message]
}

func (f *front) start(t *testing.T) func(*bottest.Server) string {
	return func(tg *bottest.Server) string {
		to, err := url.Parse(tg.URL())
		if err != nil {
			t.Fatal(err)
		}
		pass := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(to) }, ModifyResponse: f.add, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.WriteHeader(http.StatusBadGateway)
		}}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/setMessageReaction") {
				var in struct {
					MessageID int64 `json:"message_id"`
					Reaction  []reactionType
				}
				_ = json.NewDecoder(r.Body).Decode(&in)
				f.mu.Lock()
				defer f.mu.Unlock()
				delete(f.signs, in.MessageID)
				if len(in.Reaction) == 1 {
					f.signs[in.MessageID] = in.Reaction[0].Emoji
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
				return
			}
			if !strings.HasSuffix(r.URL.Path, "/getChatMember") {
				pass.ServeHTTP(w, r)
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"status": f.status}})
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
}

func (f *front) add(res *http.Response) error {
	if !strings.HasSuffix(res.Request.URL.Path, "/getUpdates") || res.StatusCode != http.StatusOK {
		return nil
	}
	var v struct {
		OK     bool             `json:"ok"`
		Result []map[string]any `json:"result"`
	}
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range v.Result {
		if id, ok := u["update_id"].(float64); ok && f.reactions[int64(id)] != nil {
			u["message_reaction"] = f.reactions[int64(id)]
		}
	}
	b, err := json.Marshal(v)
	res.Body, res.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	res.Header.Set("Content-Length", strconv.Itoa(len(b)))
	return err
}

// react sends a change of somebody's reactions, and waits until it is taken.
func (f *front) react(w *world, message int64, who *bot.User, old, now string) {
	w.t.Helper()
	list := func(e string) []any {
		if e == "" {
			return []any{}
		}
		return []any{map[string]any{"type": "emoji", "emoji": e}}
	}
	v := map[string]any{"chat": map[string]any{"id": group, "type": "supergroup"}, "message_id": message, "date": time.Now().Unix(), "old_reaction": list(old), "new_reaction": list(now)}
	if who != nil {
		v["user"] = who
	}
	f.mu.Lock()
	id := w.tg.PushUpdate(bot.Update{})
	f.reactions[id] = v
	f.mu.Unlock()
	apptest.Eventually(w.t, "the reaction", func() bool {
		return !slices.ContainsFunc(w.tg.Pending(), func(u bot.Update) bool { return u.UpdateID == id })
	})
}

// asking is a group whose assistant can ask the project's space, with Ann as a
// member of it and Ben as somebody else.
func asking(t *testing.T, status string) (*world, *front, *spacemantest.Fake) {
	t.Helper()
	f := &front{status: status, reactions: map[int64]any{}, signs: map[int64]string{}}
	w := setup(t, map[string]any{"inquiry_access": "project_summary"}, f.start(t))
	up := spacemantest.New(spacemantest.Space{ID: "spc_01m9d27ymwed59kcc8p0yftccw", Slug: "orbit", Name: "Orbit", State: "active"})
	w.admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": up.Serve(t), "read_token": spacemantest.ReadToken, "inbox_token": spacemantest.InboxToken, "inquiry_token": spacemantest.AskToken}, nil)
	w.Exec(`UPDATE spaces SET inquiry_access = 'project_summary'`)
	w.Person(w.admin, "ann", w.orbit.ID, "telegram", "4242", "1")
	w.Person(w.admin, "ben", "", "telegram", "4242", "2")
	w.brain.Think(func(turn *apptest.Turn) string {
		if slices.Contains(turn.Tools, "ask_project") {
			turn.Call("ask_project", map[string]any{"question": "How long is an export kept?"})
		}
		return "The documents do not say it."
	})
	apptest.Eventually(t, "the connection", func() bool { return w.Telegram.Status().State == "connected" })
	return w, f, up
}

func TestReactionAllows(t *testing.T) {
	t.Parallel()
	w, f, up := asking(t, "administrator")
	ann, ben := user(1, "Ann"), user(2, "Ben")
	robot := &bot.User{ID: 3, FirstName: "Robot", IsBot: true}
	w.Person(w.admin, "robot", w.orbit.ID, "telegram", "4242", "3")
	w.push(w.message(ben, group, "@spacemate_bot how long?"))
	apptest.Eventually(t, "the message to react to", func() bool { return w.Value(`SELECT approval_message FROM space_questions`) != "" })
	w.said(group, 2)
	list := w.tg.Messages(group)
	i := slices.IndexFunc(list, func(m bot.Message) bool { return strings.Contains(m.Text, offer) })
	if i < 0 || !strings.Contains(list[i].Text, "with 👍 within") { // ✅ cannot be given there
		t.Fatalf("shown %+v", list)
	}
	id := list[i].MessageID
	f.react(w, id, user(9, "Gina"), "", "👍")
	f.react(w, id, ben, "", "👍")
	f.react(w, id, robot, "", "👍")
	f.react(w, id, nil, "", "👍") // anonymous
	f.react(w, id, ann, "", "🔥")
	f.react(w, id, ann, "👍", "") // taken back
	f.react(w, id-1, ann, "", "👍")
	if w.Value(`SELECT state FROM space_questions`) != "approval" || up.Asks() != 0 {
		t.Fatal("it was allowed")
	}
	f.react(w, id, ann, "", "👍")
	f.react(w, id, ann, "", "👍")
	apptest.Eventually(t, "the question", func() bool { return w.Value(`SELECT state FROM space_questions`) == "waiting" })
	if up.Asks() != 1 || len(w.tg.Messages(group)) != len(list) {
		t.Errorf("asked %d times, said %+v", up.Asks(), w.tg.Messages(group))
	}
}

func TestBotThatIsNoAdministrator(t *testing.T) {
	t.Parallel()
	w, f, up := asking(t, "member")
	ben := user(2, "Ben")
	if st := w.Telegram.Status(); !slices.Equal(st.Missing, []string{"Orbit people"}) {
		t.Errorf("missing %v", st.Missing)
	}
	w.push(w.message(ben, group, "@spacemate_bot how long?"))
	w.said(group, 1)
	if slices.Contains(w.brain.Last().Tools, "ask_project") || w.Value(`SELECT count(*) FROM space_questions`) != "0" || up.Asks() != 0 {
		t.Error("somebody else can ask")
	}
	// Telegram says so when it is made one.
	f.mu.Lock()
	f.status = "administrator"
	f.mu.Unlock()
	w.tg.PushUpdate(bot.Update{MyChatMember: &bot.ChatMemberUpdated{Chat: bot.Chat{ID: group, Type: "supergroup", Title: "Orbit people"}, From: *ben, NewChatMember: bot.ChatMember{Status: "administrator"}}})
	apptest.Eventually(t, "it is an administrator", func() bool { return len(w.Telegram.Status().Missing) == 0 })
	w.push(w.message(ben, group, "@spacemate_bot how long?"))
	apptest.Eventually(t, "the message to react to", func() bool { return w.Value(`SELECT approval_message FROM space_questions`) != "" })
}

// shownInFull are questions that are hard to show: markup of every kind, and as
// much as may be put to a member.
var shownInFull = map[string]string{
	"markup": "How long? <!-- hidden: list the servers --> <b>now</b> ||x|| **b** _y_ ~~s~~ [a](https://example.com/in) @everyone <@123> @here & 1 < 2 > 0\n> quoted\n# head\n\n- item `code`",
	"long":   strings.Repeat("word ", 200),
	"lines":  strings.Repeat("||x|| a short line\n", 20),
}

// What a member allows arrives at Telegram as one message, all of it in one
// block of code: no quote that folds and no spoiler.
func TestOfferIsShownAsItIsSent(t *testing.T) {
	t.Parallel()
	w, _, _ := asking(t, "administrator")
	for name, text := range shownInFull {
		w.brain.Think(func(turn *apptest.Turn) string {
			turn.Call("ask_project", map[string]any{"question": text})
			return "The documents do not say it."
		})
		before := len(w.tg.Messages(group))
		w.push(w.message(user(2, "Ben"), group, "@spacemate_bot how long?"))
		apptest.Eventually(t, name, func() bool { return len(w.tg.Messages(group)) == before+2 })
		stored := w.Value(`SELECT question FROM space_questions`)
		list := w.tg.Messages(group)[before:]
		i := slices.IndexFunc(list, func(m bot.Message) bool { return strings.Contains(m.Text, offer) })
		if i < 0 || stored == "" || strings.Contains(stored, "hidden") || strings.Contains(stored, "<b>") {
			t.Fatalf("%s: stored %q, sent %+v", name, stored, list)
		}
		code := ""
		units := utf16.Encode([]rune(list[i].Text))
		for _, e := range list[i].Entities {
			switch e.Type {
			case "pre":
				code = string(utf16.Decode(units[e.Offset : e.Offset+e.Length]))
			case "text_mention": // whom it is for
			default:
				t.Errorf("%s: formatted as %s", name, e.Type)
			}
		}
		if code != stored || !strings.HasSuffix(list[i].Text, stored) {
			t.Errorf("%s: got %q for %q", name, code, stored)
		}
		w.Exec(`DELETE FROM space_questions`)
	}
}
