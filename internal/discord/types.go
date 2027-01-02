package discord

import (
	"cmp"
	"io"
	"strconv"
	"time"
)

// Intents say which events the gateway sends.
const (
	Guilds                = 1 << 0
	GuildMessages         = 1 << 9
	GuildMessageReactions = 1 << 10
	DirectMessages        = 1 << 12
	MessageContent        = 1 << 15
)

// Flags of an application: it may use the intent MessageContent.
const (
	contentIntent        = 1 << 18
	contentIntentLimited = 1 << 19
)

// Kinds of messages.
const (
	Default        = 0
	Reply          = 19
	CommandAnswer  = 20
	ThreadStarter  = 21
	ShortcutAnswer = 23
)

// Kinds of channels that are threads.
const (
	announcementThread = 10
	publicThread       = 11
	privateThread      = 12
)

// Kinds of channels that have posts, which are threads with a first message.
const (
	forum = 15
	media = 16
)

// Flags of a message.
const (
	NoPreviews = 1 << 2
	Ephemeral  = 1 << 6
)

// Reaction is what MESSAGE_REACTION_ADD says.
type Reaction struct {
	UserID    string `json:"user_id"`
	MessageID string `json:"message_id"`
	GuildID   string `json:"guild_id"`
	Member    struct {
		User User `json:"user"`
	} `json:"member"` // on a server
	Emoji struct {
		ID   string `json:"id"` // of a server's own emoji
		Name string `json:"name"`
	} `json:"emoji"`
}

// Application is what a bot belongs to.
type Application struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Flags int64  `json:"flags"`
}

// ReadsMessages reports whether the Message Content Intent is on.
func (a Application) ReadsMessages() bool {
	return a.Flags&(contentIntent|contentIntentLimited) != 0
}

// User is a person or a bot.
type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Global   string `json:"global_name"`
	Bot      bool   `json:"bot"`
}

// Name is what people see. The ID says who it is.
func (u User) Name() string { return cmp.Or(u.Global, u.Username, u.ID) }

// Attachment is a file of a message. URL is signed: whoever has it can load the
// file for some hours.
type Attachment struct {
	ID   string `json:"id"`
	Name string `json:"filename"`
	Size int64  `json:"size"`
	URL  string `json:"url"`
}

// Message is a message as the gateway and the API describe it.
type Message struct {
	ID           string   `json:"id"`
	ChannelID    string   `json:"channel_id"`
	GuildID      string   `json:"guild_id"` // only from the gateway; empty: a direct message
	Author       User     `json:"author"`
	WebhookID    string   `json:"webhook_id"`
	Type         int      `json:"type"`
	Content      string   `json:"content"`
	Mentions     []User   `json:"mentions"`
	MentionRoles []string `json:"mention_roles"`
	// MentionEveryone is set for @everyone and @here.
	MentionEveryone bool         `json:"mention_everyone"`
	Attachments     []Attachment `json:"attachments"`
	// Referenced is the message this one replies to, or the one a thread was
	// started from.
	Referenced *Message `json:"referenced_message"`
	// Forwarded are copies of the messages this one passes on.
	Forwarded []struct {
		Message Message `json:"message"`
	} `json:"message_snapshots"`
}

// Empty reports whether there is nothing to read. Without the intent
// MessageContent most messages of others look like that.
func (m Message) Empty() bool {
	return m.Content == "" && len(m.Attachments) == 0 && len(m.Forwarded) == 0
}

// Channel is a channel, a thread or a direct message.
type Channel struct {
	ID       string `json:"id"`
	GuildID  string `json:"guild_id"`
	Name     string `json:"name"`
	Type     int    `json:"type"`
	ParentID string `json:"parent_id"`
}

// Thread reports whether it is a thread. ParentID is its channel then, and
// otherwise a category.
func (c Channel) Thread() bool {
	return c.Type == announcementThread || c.Type == publicThread || c.Type == privateThread
}

// Forum reports whether what is written in it are posts.
func (c Channel) Forum() bool { return c.Type == forum || c.Type == media }

// Role is a role on a server.
type Role struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Tags struct {
		BotID string `json:"bot_id"`
	} `json:"tags"`
}

// Guild is a server.
type Guild struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Roles []Role `json:"roles"`
}

// Kinds of commands.
const (
	Slash    = 1
	Shortcut = 3 // in the menu of a message
)

// Command is what people find when they type a slash or open the menu of a
// message.
type Command struct {
	Name        string   `json:"name"`
	Type        int      `json:"type"`
	Description string   `json:"description,omitempty"`
	Options     []Option `json:"options,omitempty"`
	// Contexts and Installs say where it is offered: see Everywhere.
	Contexts []int `json:"contexts"`
	Installs []int `json:"integration_types"`
}

// Option is a text field of a command.
type Option struct {
	Name        string `json:"name"`
	Type        int    `json:"type"`
	Description string `json:"description"`
	MaxLength   int    `json:"max_length,omitempty"`
}

// Text is the type of an Option with text.
const Text = 3

// Interaction is a command somebody used.
type Interaction struct {
	ID        string   `json:"id"`
	Type      int      `json:"type"`
	Token     string   `json:"token"` // a secret for 15 minutes
	GuildID   string   `json:"guild_id"`
	ChannelID string   `json:"channel_id"`
	Channel   *Channel `json:"channel"`
	Context   int      `json:"context"`
	User      User     `json:"user"` // in a direct message
	Member    struct {
		User User `json:"user"`
	} `json:"member"` // on a server
	Data struct {
		Name    string `json:"name"`
		Type    int    `json:"type"`
		Options []struct {
			Name  string `json:"name"`
			Value any    `json:"value"`
		} `json:"options"`
		TargetID string `json:"target_id"`
		Resolved struct {
			Messages map[string]Message `json:"messages"`
		} `json:"resolved"`
	} `json:"data"`
}

// IsCommand reports whether it is a command and not a button or something else.
func (i Interaction) IsCommand() bool { return i.Type == 2 }

// Person is who used it.
func (i Interaction) Person() User {
	if i.GuildID != "" {
		return i.Member.User
	}
	return i.User
}

// Option returns the text of a field.
func (i Interaction) Option(name string) string {
	for _, o := range i.Data.Options {
		if s, ok := o.Value.(string); ok && o.Name == name {
			return s
		}
	}
	return ""
}

// Mentions says whom a message may notify. Nobody else is, whatever the text
// says.
type Mentions struct {
	Parse   []string `json:"parse"` // always empty, and always sent
	Users   []string `json:"users"`
	Replied bool     `json:"replied_user"`
}

// Only notifies these users.
func Only(users ...string) Mentions {
	return Mentions{Parse: []string{}, Users: append([]string{}, users...)}
}

// ReplyTo names the message a Post answers.
type ReplyTo struct {
	MessageID string `json:"message_id"`
	MustExist bool   `json:"fail_if_not_exists"`
}

// Post is a message to send.
type Post struct {
	Content  string   `json:"content"`
	Mentions Mentions `json:"allowed_mentions"`
	Flags    int      `json:"flags,omitempty"`
	// Nonce makes Discord return the earlier message, instead of posting a
	// second one, when the same was sent in the last minutes. At most 25
	// characters.
	Nonce   string   `json:"nonce,omitempty"`
	Enforce bool     `json:"enforce_nonce,omitempty"`
	Reply   *ReplyTo `json:"message_reference,omitempty"`
	// Attachments name what PostFiles sends; it sets them.
	Attachments []NewAttachment `json:"attachments,omitempty"`
}

// NewAttachment describes a file of a Post. ID is its place among them.
type NewAttachment struct {
	ID   int    `json:"id"`
	Name string `json:"filename"`
}

// File is a file to send.
type File struct {
	Name    string
	Content io.ReadSeeker
}

// epoch is the first moment of an ID, in Unix milliseconds.
const epoch = 1_420_070_400_000

// Time is when something with this ID was made.
func Time(id string) time.Time {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.UnixMilli(int64(n>>22) + epoch).UTC() //nolint:gosec // 42 bits
}

// Compare orders IDs by time.
func Compare(a, b string) int {
	return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
}

// After is the next possible ID, to ask for messages up to and including one.
func After(id string) string {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return id
	}
	return strconv.FormatUint(n+1, 10)
}
