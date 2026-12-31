package telegrambot

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/aurimasniekis/go-x/telegram/bot"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

// approves is the emoji used instead of one Telegram does not let people react
// with, such as ✅.
const approves = "👍"

// reactions are the emoji people can react with, from the Bot API's
// ReactionTypeEmoji.
//
//nolint:gochecknoglobals // read-only
var reactions = []string{
	"❤", "👍", "👎", "🔥", "🥰", "👏", "😁", "🤔", "🤯", "😱", "🤬", "😢", "🎉", "🤩", "🤮", "💩", "🙏", "👌", "🕊", "🤡", "🥱", "🥴", "😍", "🐳", "❤‍🔥", "🌚", "🌭", "💯", "🤣", "⚡", "🍌", "🏆",
	"💔", "🤨", "😐", "🍓", "🍾", "💋", "🖕", "😈", "😴", "😭", "🤓", "👻", "👨‍💻", "👀", "🎃", "🙈", "😇", "😨", "🤝", "✍", "🤗", "🫡", "🎅", "🎄", "☃", "💅", "🤪", "🗿", "🆒", "💘", "🙉", "🦄", "😘",
	"💊", "🙊", "😎", "👾", "🤷‍♂", "🤷", "🤷‍♀", "😡",
}

// update is an Update with what the library does not know yet.
type update struct {
	bot.Update
	MessageReaction *messageReaction `json:"message_reaction"`
}

// messageReaction is a change of the reactions of one person to a message.
// Telegram sends it to administrators only, and names no User when somebody
// reacts anonymously.
type messageReaction struct {
	Chat      bot.Chat       `json:"chat"`
	MessageID int64          `json:"message_id"`
	User      *bot.User      `json:"user"`
	Old       []reactionType `json:"old_reaction"`
	New       []reactionType `json:"new_reaction"`
}

type reactionType struct {
	Emoji string `json:"emoji"` // empty for a custom one
}

// updates waits for what is new. Reactions come only when asked for.
func updates(ctx context.Context, api *bot.Client, offset int64) (list []update, err error) {
	params := map[string]any{"timeout": int(poll / time.Second), "allowed_updates": []string{bot.UpdateMessage, bot.UpdateCallbackQuery, bot.UpdateMyChatMember, "message_reaction"}}
	if offset != 0 {
		params["offset"] = offset
	}
	return list, api.Call(ctx, "getUpdates", params, &list)
}

func (b *Bot) know(chatID int64, status string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.admin != nil {
		b.admin[chatID] = status == "administrator"
	}
}

// administers reports whether the bot is an administrator of a chat. known is
// false when Telegram does not say.
func (b *Bot) administers(ctx context.Context, chatID int64) (is, known bool) {
	api, me, err := b.current()
	if err != nil {
		return false, false
	}
	b.mu.Lock()
	is, known = b.admin[chatID]
	lately := time.Since(b.unsure[chatID]) < time.Minute
	b.mu.Unlock()
	if known || lately {
		return is, known
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var member bot.ChatMember
	if err := api.Call(ctx, "getChatMember", map[string]any{"chat_id": chatID, "user_id": me.ID}, &member); err != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.unsure != nil {
			b.unsure[chatID] = time.Now()
		}
		return false, false
	}
	b.know(chatID, member.Status)
	return member.Status == "administrator", true
}

// Reacts reports whether the bot hears of reactions in a group.
func (b *Bot) Reacts(ctx context.Context, to chat.Destination) bool {
	_, me, err := b.current()
	if err != nil || to.Private || to.Installation != strconv.FormatInt(me.ID, 10) {
		return false
	}
	id, err := strconv.ParseInt(to.ChannelID, 10, 64)
	if err != nil {
		return false
	}
	is, _ := b.administers(ctx, id)
	return is
}

// Reaction is want, if Telegram lets people react with it.
func (b *Bot) Reaction(want string) string {
	if slices.ContainsFunc(reactions, func(e string) bool { return chat.SameEmoji(e, want) }) {
		return want
	}
	return approves
}

// waiting is the sign that a question waits for its answer. Telegram has no ⏳
// to react with.
const waiting = "👀"

// SignAt is the message of the request.
func (b *Bot) SignAt(in chat.Incoming) (chat.Posted, bool) {
	// What a button sends is no message.
	if _, err := strconv.ParseInt(in.Message.ID, 10, 64); err != nil {
		return chat.Posted{}, false
	}
	return chat.Posted{Platform: chat.Telegram, Installation: in.Installation, ChannelID: in.ChannelID, ID: in.Message.ID}, true
}

// Sign reacts to a message, or takes the bot's reaction back.
func (b *Bot) Sign(ctx context.Context, on chat.Posted, put bool) error {
	api, me, err := b.current()
	if err != nil {
		return err
	}
	channel, err1 := strconv.ParseInt(on.ChannelID, 10, 64)
	message, err2 := strconv.ParseInt(on.ID, 10, 64)
	if err1 != nil || err2 != nil || on.Installation != strconv.FormatInt(me.ID, 10) {
		return chat.PermanentError{Err: errors.New("the message is not one of the connected bot")}
	}
	list := []any{}
	if put {
		list = []any{map[string]string{"type": "emoji", "emoji": waiting}}
	}
	var ok bool
	err = api.Call(ctx, "setMessageReaction", map[string]any{"chat_id": channel, "message_id": message, "reaction": list}, &ok)
	var refused *bot.Error
	if errors.As(err, &refused) && refused.Code >= 400 && refused.Code < 500 && refused.Code != 429 {
		return chat.PermanentError{Err: err}
	}
	return err
}

// reaction allows a question, if a member newly gave the emoji to the message
// that shows it. Everything else is left alone without a word.
func (b *Bot) reaction(ctx context.Context, me bot.User, r *messageReaction) error {
	if r.User == nil || r.User.ID == me.ID {
		return nil
	}
	install := strconv.FormatInt(me.ID, 10)
	on, want, ok, err := b.chat.Offered(ctx, chat.Telegram, install, strconv.FormatInt(r.Chat.ID, 10), strconv.FormatInt(r.MessageID, 10))
	if err != nil || !ok {
		return err
	}
	want = b.Reaction(want)
	given := func(list []reactionType) bool {
		return slices.ContainsFunc(list, func(t reactionType) bool { return chat.SameEmoji(t.Emoji, want) })
	}
	if !given(r.New) || given(r.Old) {
		return nil
	}
	_, err = b.chat.Approve(ctx, on, spaces.Person{Platform: chat.Telegram, Installation: install, ExternalID: strconv.FormatInt(r.User.ID, 10), Name: name(*r.User), Bot: r.User.IsBot})
	return err
}

// Status adds to the state of the connection the groups where others than
// members cannot ask the project's space, because the bot hears of no reactions
// there.
func (b *Bot) Status() chat.ConnectionStatus {
	st := b.Connection.Status()
	if st.State != chat.Connected {
		return st
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	man, err1 := settings.SpaceMan.Get(ctx, b.st.Read())
	cfg, err2 := settings.Assistant.Get(ctx, b.st.Read())
	if err1 != nil || err2 != nil || !man.HasInquiryToken || !*cfg.QuestionApproval {
		return st
	}
	list, err := b.spaces.Bindings(ctx, "")
	if err != nil {
		return st
	}
	missing := slices.Clone(st.Missing)
	for _, c := range list {
		// Only where somebody who is no member could ask.
		if c.Platform != chat.Telegram || c.Installation != st.Installation || c.SpaceID == "" || !c.Enabled ||
			c.MembersOnly != nil && *c.MembersOnly || spaces.ParseLevel(c.InquiryAccess) < spaces.ProjectSummary {
			continue
		}
		id, err := strconv.ParseInt(c.ChannelID, 10, 64)
		if err != nil || id >= 0 { // a positive ID is a person
			continue
		}
		if is, known := b.administers(ctx, id); known && !is && !slices.Contains(missing, c.Name) {
			missing = append(missing, c.Name)
		}
	}
	st.Missing = missing
	return st
}
