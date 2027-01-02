// Package telegrambot connects a Telegram bot to the conversation service, by
// long polling: the server asks Telegram, so it needs no public address.
//
// Telegram gives a bot no history. The assistant knows what was said to the
// bot, what it answered and the message somebody replied to, and nothing else.
package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/aurimasniekis/go-x/telegram/bot"
	"github.com/aurimasniekis/go-x/telegram/markdown"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

const (
	poll     = 50 * time.Second
	maxParts = 8
	typing   = 4 * time.Second // Telegram shows it for five
)

// Bot is the adapter.
type Bot struct {
	*chat.Connection
	st     *store.Store
	chat   *chat.Service
	spaces *spaces.Service
	log    *slog.Logger
	url    string

	mu  sync.Mutex
	api *bot.Client
	me  bot.User
	// admin says of a chat whether the bot is an administrator there: only then
	// Telegram tells it about reactions.
	admin map[int64]bool
	// unsure is when Telegram last did not say, so it is not asked over and over.
	unsure map[int64]time.Time
}

// New returns the adapter and registers it. url replaces the address of the
// Bot API, for tests and for a server of one's own.
func New(st *store.Store, c *chat.Service, sp *spaces.Service, log *slog.Logger, url string) *Bot {
	b := &Bot{Connection: chat.NewConnection(chat.Telegram, log), st: st, chat: c, spaces: sp, log: log, url: url}
	c.Register(chat.Telegram, b)
	return b
}

// Run keeps the bot connected until ctx ends.
func (b *Bot) Run(ctx context.Context) { b.Connection.Run(ctx, b.connect) }

func (b *Bot) current() (*bot.Client, bot.User, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.api == nil {
		return nil, b.me, errors.New("not connected to Telegram")
	}
	return b.api, b.me, nil
}

func (b *Bot) use(api *bot.Client, me bot.User) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.api, b.me, b.admin, b.unsure = api, me, map[int64]bool{}, map[int64]time.Time{}
}

func (b *Bot) connect(ctx context.Context) error {
	cfg, err := settings.Telegram.Get(ctx, b.st.Read())
	if err != nil {
		return err
	}
	b.use(nil, bot.User{})
	if !cfg.Enabled {
		return chat.ErrOff
	}
	token, err := settings.Telegram.Secret(ctx, b.st, "token")
	if err != nil {
		return err
	}
	if token == "" {
		return errors.New("the bot token is missing")
	}
	b.Set(ctx, chat.ConnectionStatus{State: chat.Connecting})
	opts := []bot.Option{bot.WithLogger(b.log)}
	if b.url != "" {
		opts = append(opts, bot.WithBaseURL(b.url))
	}
	api, err := bot.New(token, opts...)
	if err != nil {
		return err
	}
	me, err := api.GetMe(ctx)
	if err != nil {
		return err
	}
	hook, err := api.GetWebhookInfo(ctx)
	if err != nil {
		return err
	}
	if hook.URL != "" { // another program has this bot; taking it over would break that
		return errors.New("this bot has a webhook, so another program uses it: remove the webhook or make a bot of its own")
	}
	if err := api.SetMyCommands(ctx, &bot.SetMyCommandsParams{Commands: commands()}); err != nil {
		b.log.Warn("set the commands of the Telegram bot", "error", err)
	}
	b.use(api, me)
	b.Set(ctx, chat.ConnectionStatus{State: chat.Connected, Name: "@" + me.Username, Installation: strconv.FormatInt(me.ID, 10)})
	var offset int64
	for {
		list, err := updates(ctx, api, offset)
		if err != nil {
			return err
		}
		for _, u := range list {
			// Asking for the next one confirms this one, so it is stored first.
			if err := b.update(ctx, api, me, u); err != nil {
				return fmt.Errorf("store a Telegram update: %w", err)
			}
			offset = u.UpdateID + 1
		}
	}
}

func commands() []bot.BotCommand {
	return []bot.BotCommand{
		{Command: "help", Description: "What I can do"},
		{Command: "ask", Description: "Ask about the project"},
		{Command: "task", Description: "Propose a task"},
		{Command: "tasks", Description: "List tasks, or search them"},
		{Command: "status", Description: "How far a task is, such as /status ORB-42"},
		{Command: "mine", Description: "What I requested"},
		{Command: "spaces", Description: "Choose a space"},
		{Command: "space", Description: "Which space this is about"},
		{Command: "new", Description: "Start a new conversation"},
		{Command: "cancel", Description: "Stop the current answer"},
	}
}

func (b *Bot) update(ctx context.Context, api *bot.Client, me bot.User, u update) error {
	switch {
	case u.MessageReaction != nil:
		return b.reaction(ctx, me, u.MessageReaction)
	case u.Message != nil:
		return b.message(ctx, me, u.Message)
	case u.CallbackQuery != nil:
		return b.tapped(ctx, api, me, u.CallbackQuery)
	case u.MyChatMember != nil:
		return b.joined(ctx, me, u.MyChatMember)
	}
	return nil
}

// joined records a group the bot was added to, so that an administrator can
// choose its space before anybody writes there.
func (b *Bot) joined(ctx context.Context, me bot.User, m *bot.ChatMemberUpdated) error {
	b.know(m.Chat.ID, m.NewChatMember.Status)
	if m.Chat.Type != "group" && m.Chat.Type != "supergroup" || m.NewChatMember.Status == "left" || m.NewChatMember.Status == "kicked" {
		return nil
	}
	return b.chat.Joined(ctx, chat.Telegram, strconv.FormatInt(me.ID, 10), strconv.FormatInt(m.Chat.ID, 10), m.Chat.Title)
}

func (b *Bot) message(ctx context.Context, me bot.User, m *bot.Message) error {
	if m.From == nil || m.From.IsBot || m.SenderChat != nil || m.Chat.Type == "channel" {
		return nil
	}
	text, entities := m.Text, m.Entities
	if text == "" {
		text, entities = m.Caption, m.CaptionEntities
	}
	private := m.Chat.Type == "private"
	command, rest, mentioned := address(me, text, entities)
	in := b.incoming(me, m.Chat, m, *m.From)
	if !private && !mentioned && command == "" {
		if m.ReplyToMessage == nil || m.ReplyToMessage.From == nil || m.ReplyToMessage.From.ID != me.ID {
			return nil
		}
		bind, ok, err := b.spaces.Resolve(ctx, b.st.Read(), chat.Telegram, in.Installation, in.ChannelID, in.TopicID)
		if err != nil || !ok || !bind.ReplyTriggers {
			return err
		}
	}
	in.Message.Text, in.Message.Attached = rest, attached(m)
	if private && m.MediaGroupID != "" {
		// Telegram sends every picture of an album as a message of its own.
		in.Key, in.Album = "telegram:"+in.Installation+":"+in.ChannelID+":album:"+m.MediaGroupID, true
	}
	if command != "" {
		in.Command, in.Args = chat.Parse(command + " " + rest)
	} else {
		in.Command, in.Args = chat.Plain(in.Message.Text)
	}
	if in.Message.Text == "" && len(in.Message.Attached) > 0 && (command == "" || command == "ask") {
		in.Command = "" // the files are the request
	} else if in.Message.Text == "" {
		if in.Message.Text = "/" + command; command == "" {
			if in.Message.Text = "(only a mention: help with the message it replies to)"; m.ReplyToMessage == nil {
				in.Command, in.Message.Text = "help", "help"
			}
		} else if command == "ask" {
			in.Command = "help"
		}
	}
	if r := m.ReplyToMessage; r != nil && r.From != nil && (!m.IsTopicMessage || r.MessageID != m.MessageThreadID) {
		in.Message.ReplyTo = strconv.FormatInt(r.MessageID, 10)
		t, with := strings.TrimSpace(r.Text+r.Caption), attached(r)
		if t == "" && len(with) > 0 {
			t = chat.OnlyFiles
		}
		if t != "" {
			in.Supplied = []chat.Message{{ID: in.Message.ReplyTo, AuthorID: strconv.FormatInt(r.From.ID, 10), AuthorName: name(*r.From), Kind: kind(me, *r.From), Text: t, At: r.Time().UTC(), Attached: with}}
		}
	}
	_, err := b.chat.Accept(ctx, in)
	return err
}

func (b *Bot) incoming(me bot.User, c bot.Chat, m *bot.Message, from bot.User) chat.Incoming {
	install, channel, user, id := strconv.FormatInt(me.ID, 10), strconv.FormatInt(c.ID, 10), strconv.FormatInt(from.ID, 10), strconv.FormatInt(m.MessageID, 10)
	topic := ""
	if m.IsTopicMessage && m.MessageThreadID != 0 {
		topic = strconv.FormatInt(m.MessageThreadID, 10)
	}
	in := chat.Incoming{Key: "telegram:" + install + ":" + channel + ":" + id, Platform: chat.Telegram, Installation: install, ChannelID: channel, ChannelName: c.Title, TopicID: topic, ThreadID: topic,
		Private: c.Type == "private", Person: spaces.Person{Platform: chat.Telegram, Installation: install, ExternalID: user, Name: name(from)},
		Message: chat.Message{ID: id, AuthorID: user, AuthorName: name(from), Kind: chat.Human, At: m.Time().UTC()},
		To:      chat.Destination{Installation: install, ChannelID: channel, TopicID: topic, ReplyTo: id, MentionID: user, MentionName: name(from), Private: c.Type == "private"}}
	if c.Type == "supergroup" { // the only chats whose messages have an address
		in.URL = "https://t.me/c/" + strings.TrimPrefix(channel, "-100") + "/" + id
	}
	if in.Private {
		in.To.ReplyTo = ""
	}
	return in
}

// tapped takes a button of a message of the bot.
func (b *Bot) tapped(ctx context.Context, api *bot.Client, me bot.User, q *bot.CallbackQuery) error {
	defer func() { _ = api.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{CallbackQueryID: q.ID}) }()
	command, args, ok := strings.Cut(q.Data, ":")
	if !ok || command != "space" || q.Message == nil || q.Message.Chat.Type != "private" || q.From.IsBot {
		return nil
	}
	in := b.incoming(me, q.Message.Chat, q.Message, q.From)
	in.Key = "telegram:" + in.Installation + ":tap:" + q.ID
	in.Message.ID, in.Message.At, in.Message.Text = "tap:"+q.ID, time.Now().UTC(), "/space "+args
	in.Command, in.Args = "space", args
	_, err := b.chat.Accept(ctx, in)
	return err
}

func name(u bot.User) string {
	if n := strings.TrimSpace(u.FirstName + " " + u.LastName); n != "" {
		return n
	}
	return u.Username
}

func kind(me, u bot.User) string {
	switch {
	case u.ID == me.ID:
		return chat.Assistant
	case u.IsBot:
		return chat.Bot
	}
	return chat.Human
}

// address finds out whether a text is for the bot, from the entities Telegram
// marked, and takes the mention or the command out of it.
func address(me bot.User, text string, entities []bot.MessageEntity) (command, rest string, mentioned bool) {
	u := utf16.Encode([]rune(text))
	cut := [][2]int{}
	for _, e := range entities {
		if e.Offset < 0 || e.Length <= 0 || e.Offset+e.Length > len(u) {
			continue
		}
		part := string(utf16.Decode(u[e.Offset : e.Offset+e.Length]))
		switch e.Type {
		case "mention":
			if !strings.EqualFold(part, "@"+me.Username) {
				continue
			}
		case "text_mention":
			if e.User == nil || e.User.ID != me.ID {
				continue
			}
		case "bot_command":
			word, to, named := strings.Cut(strings.TrimPrefix(part, "/"), "@")
			word = strings.ToLower(word)
			if e.Offset != 0 || named && !strings.EqualFold(to, me.Username) || !slices.Contains(chat.Commands, word) {
				continue
			}
			command = word
		default:
			continue
		}
		mentioned = true
		cut = append(cut, [2]int{e.Offset, e.Offset + e.Length})
	}
	for _, c := range slices.Backward(cut) {
		u = slices.Delete(u, c[0], c[1])
	}
	return command, strings.TrimSpace(string(utf16.Decode(u))), mentioned
}

// Working shows that the bot is typing until ctx ends.
func (b *Bot) Working(ctx context.Context, in chat.Incoming) {
	api, _, err := b.current()
	if err != nil {
		return
	}
	id, _ := strconv.ParseInt(in.ChannelID, 10, 64)
	topic, _ := strconv.ParseInt(in.TopicID, 10, 64)
	params := map[string]any{"chat_id": id, "action": "typing"}
	if topic != 0 {
		params["message_thread_id"] = topic
	}
	go func() {
		for ctx.Err() == nil {
			var ok bool
			if api.Call(ctx, "sendChatAction", params, &ok) != nil {
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(typing):
			}
		}
	}()
}

// Send posts Markdown as text with entities, in as many messages as it needs.
// In a group it answers the request, or else names the person it is for.
func (b *Bot) Send(ctx context.Context, to chat.Destination, text string) (string, error) {
	api, channel, err := b.at(to)
	if err != nil {
		return "", err
	}
	topic, _ := strconv.ParseInt(to.TopicID, 10, 64)
	reply, _ := strconv.ParseInt(to.ReplyTo, 10, 64)
	msg := markdown.Parse(text).Render(markdown.Options{MaxParts: maxParts, Limit: markdown.MessageLimit - 200})
	first := ""
	for i, part := range msg.Parts {
		p := &bot.SendMessageParams{ChatID: channel, MessageThreadID: topic, Text: part.Text, Entities: part.Entities, LinkPreviewOptions: &bot.LinkPreviewOptions{IsDisabled: true}}
		if i == 0 && reply != 0 {
			p.ReplyParameters = &bot.ReplyParameters{MessageID: reply, AllowSendingWithoutReply: true}
		} else if i == 0 {
			mention(p, to)
		}
		if i == len(msg.Parts)-1 && to.Private && len(to.Choices) > 0 {
			keys := bot.InlineKeyboardMarkup{}
			for _, c := range to.Choices {
				if data := c.Command + ":" + c.Args; len(data) <= 64 {
					keys.InlineKeyboard = append(keys.InlineKeyboard, []bot.InlineKeyboardButton{{Text: c.Label, CallbackData: data}})
				}
			}
			p.ReplyMarkup = &keys
		}
		sent, err := api.SendMessage(ctx, p)
		if wait, ok := bot.RetryAfter(err); ok && i > 0 && wait < 20*time.Second {
			// Starting over would repeat the parts already there.
			select {
			case <-ctx.Done():
			case <-time.After(wait):
				sent, err = api.SendMessage(ctx, p)
			}
		}
		if err != nil {
			return first, failure(err)
		}
		if i == 0 {
			first = strconv.FormatInt(sent.MessageID, 10)
		}
	}
	return first, nil
}

// at is the connection and the chat of a destination.
func (b *Bot) at(to chat.Destination) (*bot.Client, int64, error) {
	api, me, err := b.current()
	if err != nil {
		return nil, 0, chat.RetryError{Err: err} // nothing was sent
	}
	if to.Installation != strconv.FormatInt(me.ID, 10) {
		return nil, 0, chat.PermanentError{Err: errors.New("the bot is not the connected one")}
	}
	channel, err := strconv.ParseInt(to.ChannelID, 10, 64)
	if err != nil {
		return nil, 0, chat.PermanentError{Err: err}
	}
	return api, channel, nil
}

// mention starts a text in a group with the name of the person it is for, which
// notifies them.
func mention(p *bot.SendMessageParams, to chat.Destination) {
	user, _ := strconv.ParseInt(to.MentionID, 10, 64)
	if to.Private || user == 0 {
		return
	}
	who := to.MentionName
	shift := markdown.UTF16Len(who + ": ")
	for j := range p.Entities {
		p.Entities[j].Offset += shift
	}
	p.Text = who + ": " + p.Text
	p.Entities = append([]bot.MessageEntity{{Type: "text_mention", Offset: 0, Length: markdown.UTF16Len(who), User: &bot.User{ID: user, FirstName: who}}}, p.Entities...)
}

func failure(err error) error {
	if wait, ok := bot.RetryAfter(err); ok {
		return chat.RetryError{Err: err, After: wait}
	}
	if bot.IsPermanent(err) {
		return chat.PermanentError{Err: err}
	}
	return err
}
