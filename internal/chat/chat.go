// Package chat is the one conversation service behind the web chat, Slack,
// Telegram and Discord. An adapter turns what its platform sends into an Incoming, which
// is stored before the platform hears that it arrived. A worker then finds
// the space, reads the discussion, answers a command itself or asks the
// assistant, and stores the answer, which another worker sends.
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aurimasniekis/go-x/pubsub"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Platforms.
const (
	Web      = "web"
	Slack    = "slack"
	Telegram = "telegram"
	Discord  = "discord"
)

// names are what people call the chat platforms.
//
//nolint:gochecknoglobals // read-only
var names = map[string]string{Slack: "Slack", Telegram: "Telegram", Discord: "Discord"}

// Kinds of authors.
const (
	Human     = "human"
	Assistant = "assistant"
	Bot       = "bot"
)

// Message is one message of a discussion.
type Message struct {
	ID         string    `json:"id"`
	AuthorID   string    `json:"author_id"`
	AuthorName string    `json:"author"`
	Kind       string    `json:"kind"`
	Text       string    `json:"text"`
	ReplyTo    string    `json:"reply_to,omitempty"`
	At         time.Time `json:"at"`

	// Attached is what the platform says about the files of the message.
	Attached []files.Announced `json:"-"`
	// Files are the same files as they are stored.
	Files []files.File `json:"-"`
}

// OnlyFiles stands for the text of a message that has none.
const OnlyFiles = "(no text, only files)"

// Incoming is a message somebody addressed to SpaceMate. Only what is one may
// become an Incoming: adapters leave everything else alone.
type Incoming struct {
	// Key makes accepting idempotent: platforms deliver again.
	Key          string `json:"key"`
	Platform     string `json:"platform"`
	Installation string `json:"installation"`
	ChannelID    string `json:"channel_id"`
	ChannelName  string `json:"channel_name"`
	TopicID      string `json:"topic_id"`
	// ThreadID identifies the conversation in the channel.
	ThreadID string `json:"thread_id"`
	// Private is a conversation nobody else reads.
	Private bool          `json:"private"`
	Person  spaces.Person `json:"person"`
	Message Message       `json:"message"`
	URL     string        `json:"url"`
	// Command is set for an explicit command, which needs no assistant.
	Command string `json:"command,omitempty"`
	Args    string `json:"args,omitempty"`
	// To is where the answer goes.
	To Destination `json:"to"`

	// Actor and SpaceID are set by the web, where both are known.
	Actor   spaces.Actor `json:"actor"`
	SpaceID string       `json:"space_id,omitempty"`
	// Supplied is context that came with the message, such as the message it
	// replies to.
	Supplied []Message `json:"supplied,omitempty"`
	// Until is the last message of the discussion that counts, when that is
	// not Message, as for a shortcut on an older message.
	Until string `json:"until,omitempty"`
	// Untagged says that nothing addressed it to SpaceMate: see FollowUp.
	Untagged bool `json:"untagged,omitempty"`
	// Alone is a request without a discussion, such as a slash command.
	Alone bool `json:"alone,omitempty"`
	// Files are uploads of Actor that go with Message, as the web sends them.
	Files []string `json:"files,omitempty"`
	// Album says that Message is one of several that belong together and share
	// Key. The first waits for the others.
	Album bool `json:"album,omitempty"`
	// Unsure says that the platform may not have told which files Message has.
	Unsure bool `json:"unsure,omitempty"`
}

// Destination is where a message goes. The adapter adds the mention itself.
type Destination struct {
	Installation string `json:"installation"`
	ChannelID    string `json:"channel_id"`
	TopicID      string `json:"topic_id,omitempty"`
	ThreadID     string `json:"thread_id,omitempty"`
	ReplyTo      string `json:"reply_to,omitempty"`
	// MentionID is the person the message is for.
	MentionID   string `json:"mention_id,omitempty"`
	MentionName string `json:"mention_name,omitempty"`
	// Ephemeral is only shown to that person.
	Ephemeral bool `json:"ephemeral,omitempty"`
	Private   bool `json:"private,omitempty"`
	// Title is the name of the thread, where the answer starts one.
	Title string `json:"title,omitempty"`
	// Interaction lets the platform show the answer to a command. It is a secret
	// for as long as it is valid.
	Interaction string `json:"interaction,omitempty"`
	// Choices are answers to pick from, where the platform has buttons.
	Choices []Choice `json:"choices,omitempty"`
}

// Choice is a button that sends a command.
type Choice struct {
	Label   string `json:"label"`
	Command string `json:"command"`
	Args    string `json:"args"`
}

// History is a discussion up to and including a message.
type History struct {
	Messages []Message
	// Missing says why the history is not complete; empty: it is.
	Missing string
	// Shared says that more than one person has written in the thread.
	Shared bool
}

// Platform is what an adapter offers to the service.
type Platform interface {
	// Send delivers Markdown and returns the platform's ID of it.
	Send(ctx context.Context, to Destination, markdown string) (id string, err error)
	// Working shows that an answer is being made. It may do nothing.
	Working(ctx context.Context, in Incoming)
}

// Reader is a platform that lets a bot read earlier messages. For another one
// the discussion is what was said to SpaceMate and what it answered.
type Reader interface {
	// History reads the discussion a message belongs to.
	History(ctx context.Context, in Incoming) (History, error)
}

// Fetcher is a platform whose messages have files.
type Fetcher interface {
	// Fetch writes the content of the file at ref, which is from an Announced of
	// this platform. ctx has a deadline. A files.NotTaken says that trying again
	// does not help. No error may hold a token or an address.
	Fetch(ctx context.Context, ref string, w io.Writer) error
}

// PermanentError is an error of Send that trying again cannot repair.
type PermanentError struct{ Err error }

func (e PermanentError) Error() string { return e.Err.Error() }
func (e PermanentError) Unwrap() error { return e.Err }

// RetryError is an error of Send with the time the platform asks to wait.
type RetryError struct {
	Err   error
	After time.Duration
}

func (e RetryError) Error() string { return e.Err.Error() }
func (e RetryError) Unwrap() error { return e.Err }

// RetryAfter is the time to wait.
func (e RetryError) RetryAfter() time.Duration { return e.After }

// Job is a question for the assistant.
type Job struct {
	System, Prompt string
	Images         []Image
	Tools          *mcp.Server // nil: none
	// OnText hears the answer as it grows; it may be nil.
	OnText func(delta string)
}

// Image is a picture the assistant sees.
type Image struct {
	Label     string // in front of it: its number, name and author
	MediaType string
	Data      []byte
}

// Answer is what the assistant said and used.
type Answer struct {
	Text, Model               string
	Turns                     int
	InputTokens, OutputTokens int64
	CostUSD                   float64
}

// NotReady is the error of a Runtime that cannot run yet, such as while its
// program is downloaded. Say is what the chat says then; Err is the cause.
type NotReady struct {
	Say string
	Err error
}

func (e *NotReady) Error() string { return e.Err.Error() }

// Unwrap returns the cause.
func (e *NotReady) Unwrap() error { return e.Err }

// Runtime asks a model. It must give it no tools but those of the job.
type Runtime interface {
	Ask(ctx context.Context, cfg settings.AssistantValues, job Job) (Answer, error)
}

// Live is what a watching browser hears while an answer is made.
type Live struct {
	InvocationID string `json:"invocation_id"`
	Delta        string `json:"delta,omitempty"`
	Tool         string `json:"tool,omitempty"`
	Done         bool   `json:"done,omitempty"`
}

// Service runs conversations.
type Service struct {
	st        *store.Store
	spaces    *spaces.Service
	board     *board.Service
	files     *files.Service
	runtime   Runtime
	log       *slog.Logger
	url       func() string
	live      *pubsub.Bus[Live]
	platforms map[string]Platform
	knowledge knowledge

	// upstream is what is known about asking SpaceMan, and now the clock of the
	// questions, which a test sets.
	upstream upstream
	now      func() time.Time

	wake, wakeSender, wakeQuestions chan struct{}
	wakeSigns, wakeShares           chan struct{}
	mu                              sync.Mutex
	running                         map[string]context.CancelFunc
	wg                              sync.WaitGroup
	// FirstLook is how long after asking a project's space SpaceMan is first
	// asked for the answer. The demo shortens it.
	FirstLook time.Duration
	// ReadFor, ReadPause and WaitFor bound the reading of a thread; tests
	// shorten them. See FollowUp.
	ReadFor, ReadPause, WaitFor time.Duration
	pauses                      map[string]time.Time // threads left alone, by conversation
	// Observe hears of every finished answer, for metrics; it may be nil.
	Observe func(platform, outcome string, a Answer, took time.Duration)
}

// New returns the service. url gives the address of the web application.
func New(st *store.Store, sp *spaces.Service, b *board.Service, f *files.Service, rt Runtime, log *slog.Logger, url func() string) *Service {
	s := &Service{st: st, spaces: sp, board: b, files: f, runtime: rt, log: log, url: url, live: pubsub.New[Live](), platforms: map[string]Platform{},
		wake: make(chan struct{}, 1), wakeSender: make(chan struct{}, 1), wakeQuestions: make(chan struct{}, 1), wakeSigns: make(chan struct{}, 1), wakeShares: make(chan struct{}, 1), now: time.Now, FirstLook: firstLook, running: map[string]context.CancelFunc{},
		ReadFor: readFor, ReadPause: readPause, WaitFor: waitFor, pauses: map[string]time.Time{}}
	s.knowledge.fetch = s.fetchFile
	st.OnRecord(s.recorded)
	b.PostTo(s)
	return s
}

// Register adds a platform. Call it before the workers run.
func (s *Service) Register(name string, p Platform) { s.platforms[name] = p }

func kick(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

const limited = "limited"

// Accept stores a message for the worker. Once it returns without an error,
// the message is answered even if the server stops now. id is empty when the
// platform delivered the message before.
func (s *Service) Accept(ctx context.Context, in Incoming) (id string, err error) {
	id, err = ulid.NewPrefixed("inv")
	if err != nil {
		return "", err
	}
	if in.Message.Text == "" && len(in.Message.Attached) > 0 {
		in.Message.Text = OnlyFiles
	}
	var conv string
	err = s.st.Tx(ctx, "chat.accept", func(tx *sqlitedb.Tx) error {
		var known int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM invocations WHERE dedupe_key = ?`, in.Key).Scan(&known); err != nil {
			return err
		}
		if known > 0 {
			id = ""
			if in.Album {
				return s.join(ctx, tx, in)
			}
			return nil
		}
		conv, err = s.add(ctx, tx, id, &in)
		return err
	})
	if err == nil && id != "" && in.Command == "cancel" && in.Private {
		// Now: the command itself waits behind what it should stop.
		_, err = s.cancel(ctx, conv, id)
	}
	return id, err
}

// add stores a new request and its message, and returns its conversation.
func (s *Service) add(ctx context.Context, tx *sqlitedb.Tx, id string, in *Incoming) (string, error) {
	requester, pays := in.Actor.UserID, in.Actor.UserID
	var identity string
	if in.Platform != Web {
		who, err := s.spaces.Meet(ctx, tx, in.Person)
		if err != nil {
			return "", err
		}
		requester, identity, pays = who.ID, who.ID, payer(who.Actor())
		if !in.Private {
			if err := s.spaces.Discovered(ctx, tx, in.Platform, in.Installation, in.ChannelID, in.TopicID, in.ChannelName); err != nil {
				return "", err
			}
		}
		if in.Private {
			in.Actor = who.Actor()
		}
	}
	conv, space, err := s.conversation(ctx, tx, *in, identity)
	if err != nil {
		return "", err
	}
	if over, err := s.over(ctx, tx, requester, space); err != nil {
		return "", err
	} else if over && in.Command == "" {
		in.Command = limited
	}
	for _, m := range in.Supplied {
		if err := supply(ctx, tx, conv, in.Platform, pays, m); err != nil {
			return "", err
		}
	}
	if err := saveMessage(ctx, tx, conv, "trigger", in.Message); err != nil {
		return "", err
	}
	if err := announce(ctx, tx, conv, in.Platform, pays, in.Message); err != nil {
		return "", err
	}
	if len(in.Files) > 0 {
		var seq int64
		if err := tx.QueryRowContext(ctx, `SELECT seq FROM conversation_messages WHERE conversation_id = ? AND external_id = ?`, conv, in.Message.ID).Scan(&seq); err != nil {
			return "", err
		}
		if err := files.ToMessage(ctx, tx, seq, in.Actor.UserID, in.Files); err != nil {
			return "", err
		}
	}
	request, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	due := tx.Now()
	if in.Album {
		due = due.Add(albumWait)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO invocations (id, seq, dedupe_key, conversation_id, requester, space_id, request, state, next_attempt_at, created_at)
		VALUES (?, (SELECT coalesce(max(seq), 0) + 1 FROM invocations), ?, ?, ?, ?, ?, 'queued', ?, ?)`, id, in.Key, conv, requester, space, string(request), due.UnixMilli(), tx.NowMillis()); err != nil {
		return "", err
	}
	tx.AfterCommit(func() { kick(s.wake) })
	return conv, s.st.Notify(ctx, tx, store.Change{Kind: "conversation", Action: "update", ID: conv})
}

// over reports whether the person or the space used up its hour.
func (s *Service) over(ctx context.Context, tx *sqlitedb.Tx, requester, space string) (bool, error) {
	cfg, err := settings.Assistant.Get(ctx, tx)
	if err != nil {
		return false, err
	}
	var mine, all int
	since := tx.Now().Add(-time.Hour).UnixMilli()
	err1 := tx.QueryRowContext(ctx, `SELECT count(*) FROM invocations WHERE requester = ? AND created_at > ?`, requester, since).Scan(&mine)
	err2 := tx.QueryRowContext(ctx, `SELECT count(*) FROM invocations WHERE space_id = ? AND space_id <> '' AND created_at > ?`, space, since).Scan(&all)
	return cfg.PersonHourlyLimit > 0 && mine >= cfg.PersonHourlyLimit || cfg.SpaceHourlyLimit > 0 && all >= cfg.SpaceHourlyLimit, errors.Join(err1, err2)
}

// conversation finds or starts the conversation of a message and returns its
// space, if it has one.
func (s *Service) conversation(ctx context.Context, tx *sqlitedb.Tx, in Incoming, identity string) (id, space string, err error) {
	space = in.SpaceID
	if in.Platform != Web && !in.Private {
		b, ok, err := s.spaces.Resolve(ctx, tx, in.Platform, in.Installation, in.ChannelID, in.TopicID)
		if err != nil {
			return "", "", err
		}
		if ok {
			space = b.SpaceID
		}
	}
	id, err = ulid.NewPrefixed("cnv")
	if err != nil {
		return "", "", err
	}
	title := []rune(in.Message.Text)
	null := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	user := in.Actor.UserID
	if !in.Private {
		user, identity = "", "" // a shared thread belongs to nobody
	}
	var kept *string
	err = tx.QueryRowContext(ctx, `INSERT INTO conversations (id, platform, installation, channel_id, thread_id, space_id, private, user_id, identity_id, title, url, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (platform, installation, channel_id, thread_id) DO UPDATE SET updated_at = excluded.updated_at,
		space_id = coalesce(excluded.space_id, space_id), user_id = excluded.user_id RETURNING id, space_id`,
		id, in.Platform, in.Installation, in.ChannelID, in.ThreadID, null(space), in.Private, null(user), null(identity), string(title[:min(len(title), 120)]), in.URL,
		tx.NowMillis(), tx.NowMillis()).Scan(&id, &kept)
	if kept != nil {
		space = *kept
	}
	return id, space, err
}

func saveMessage(ctx context.Context, tx *sqlitedb.Tx, conversation, kind string, m Message) error {
	author := m.Kind
	if author == "" {
		author = Human
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO conversation_messages (conversation_id, external_id, author_id, author_name, author_kind, kind, content, reply_to, sent_at, stored_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (conversation_id, external_id) DO UPDATE SET content = CASE WHEN kind = 'answer' THEN content ELSE excluded.content END, author_name = excluded.author_name,
		kind = CASE WHEN excluded.kind = 'trigger' THEN 'trigger' ELSE kind END`,
		conversation, m.ID, m.AuthorID, m.AuthorName, author, kind, m.Text, m.ReplyTo, m.At.UnixMilli(), tx.NowMillis())
	return err
}

// Joined records a channel the bot was added to.
func (s *Service) Joined(ctx context.Context, platform, installation, channel, name string) error {
	return s.st.Tx(ctx, "chat.joined", func(tx *sqlitedb.Tx) error {
		return s.spaces.Discovered(ctx, tx, platform, installation, channel, "", name)
	})
}

// think asks the model. The stored credential goes nowhere else.
func (s *Service) think(ctx context.Context, cfg settings.AssistantValues, job Job) (Answer, error) {
	var err error
	if cfg.Auth != settings.ClaudeHost {
		if cfg.Credential, err = settings.Assistant.Secret(ctx, s.st, "credential"); err != nil {
			return Answer{}, err
		}
	}
	return s.runtime.Ask(ctx, cfg, job)
}
