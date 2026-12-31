// Package discordbot connects Discord to the conversation service, over the
// gateway: the server opens the connection, so it needs no public address.
//
// Unlike Slack, Discord sends every message of the channels the bot can see.
// What is not a request is dropped here: it is neither stored nor logged.
//
// The rules of a shared channel are as in Slack: only a new message that
// mentions the bot is a request, and the next ones of its person in a thread
// that only they write in (see chat.FollowUp), unless the channel says that a
// reply to the bot counts. The answer goes into a thread, and it starts with a
// mention of whoever asked.
package discordbot

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

const (
	// Command and Shortcut are what people find in Discord.
	Command  = "spacemate"
	Shortcut = "Create a task"
	field    = "text"

	// ContentIntent is what the page calls missing when it is off.
	ContentIntent = "Message Content Intent"

	agent    = "DiscordBot (https://github.com/aurimasniekis/go-spacemate, 1)"
	fileHost = "https://cdn.discordapp.com"
	site     = "https://discord.com/channels/"

	maxPages = 50
	recent   = 40 // messages of a direct message
	rolling  = 12 * time.Hour
	nameAge  = time.Hour
	// refusedAge is short: the bot may get access at any time, and a mention
	// that is dropped meanwhile gets no answer.
	refusedAge = time.Minute
	// maxKnown is how many channels, and how many servers, are remembered.
	maxKnown = 5000
	// lookupFor is how long all questions about one event may take together.
	lookupFor = 5 * time.Second
	// giveUpAfter is how long Discord may fail to answer about one event, while
	// it answers otherwise, before the event is dropped. Attempts further apart
	// than maxGap say nothing about the time between them.
	giveUpAfter = 5 * time.Minute
	maxGap      = 2 * time.Minute
	// deferring is how many commands are told at once that they arrived.
	deferring = 16
	typing    = 8 * time.Second // Discord shows it for ten
	// saveEvery is how often the place in the events is stored when no request
	// comes. An older one only makes Discord send more again.
	saveEvery = 30 * time.Second
)

// Bot is the adapter.
type Bot struct {
	*chat.Connection
	st     *store.Store
	chat   *chat.Service
	spaces *spaces.Service
	log    *slog.Logger
	url    string // of the API; empty: the real one
	// lanes hold what waits for a thread to be read.
	lanes *chat.Lanes

	mu       sync.Mutex
	conn     *connected
	channels map[string]known[discord.Channel]
	guilds   map[string]known[discord.Guild]
	waiting  stall
	// gaveUp is when an event was last dropped for want of an answer about a
	// channel or server, by its ID.
	gaveUp map[string]known[struct{}]
	// The times a test shortens.
	quiet, refused, giveUp time.Duration

	defers chan struct{}
}

// stall is the event that waits because Discord fails to answer about it.
type stall struct {
	event string
	spent time.Duration
	at    time.Time // of the last attempt that counts
}

// lookupError says that Discord did not answer a question an event needs.
type lookupError struct {
	id  string // what was asked about
	err error
}

func (e lookupError) Error() string {
	return "a message waits, because Discord does not answer about its channel: " + e.err.Error()
}
func (e lookupError) Unwrap() error { return e.err }

type connected struct {
	api      *discord.Client
	app, bot string
	reads    bool // the Message Content Intent is on
	files    *chat.Downloads
	// ctx ends with the connection the settings ask for, not with each new one
	// to the gateway, as that of an event does.
	ctx context.Context //nolint:containedctx // for what waits in a lane
}

// known is something looked up. ok is false when Discord refused.
type known[T any] struct {
	v  T
	ok bool
	at time.Time
}

// New returns the adapter and registers it. url replaces the address of
// Discord's API, for tests.
func New(st *store.Store, c *chat.Service, sp *spaces.Service, log *slog.Logger, url string) *Bot {
	b := &Bot{Connection: chat.NewConnection(chat.Discord, log), st: st, chat: c, spaces: sp, log: log, url: url, lanes: chat.NewLanes(log),
		refused: refusedAge, giveUp: giveUpAfter, defers: make(chan struct{}, deferring)}
	b.use(nil)
	c.Register(chat.Discord, b)
	return b
}

// Run keeps the bot connected until ctx ends.
func (b *Bot) Run(ctx context.Context) {
	b.Connection.Run(ctx, b.connect)
	b.lanes.Wait()
}

//nolint:gochecknoglobals // sentinel
var errNotConnected = errors.New("not connected to Discord")

func (b *Bot) current() (*connected, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == nil {
		return nil, errNotConnected
	}
	return b.conn, nil
}

func (b *Bot) use(c *connected) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.conn, b.channels, b.guilds = c, map[string]known[discord.Channel]{}, map[string]known[discord.Guild]{}
	b.gaveUp = map[string]known[struct{}]{}
}

func (b *Bot) connect(ctx context.Context) error {
	cfg, err := settings.Discord.Get(ctx, b.st.Read())
	if err != nil {
		return err
	}
	b.use(nil)
	if !cfg.Enabled {
		return chat.ErrOff
	}
	token, err := settings.Discord.Secret(ctx, b.st, "token")
	if err != nil {
		return err
	}
	if token == "" {
		return errors.New("the bot token is missing")
	}
	b.Set(ctx, chat.ConnectionStatus{State: chat.Connecting})
	api := discord.New(token, b.url, agent)
	app, err1 := api.Application(ctx)
	if discord.Status(err1) == http.StatusUnauthorized {
		return b.halt(ctx, chat.ConnectionStatus{}, errors.New("the bot token is not valid"), time.Time{})
	}
	me, err2 := api.Me(ctx)
	if err := errors.Join(err1, err2); err != nil {
		return fmt.Errorf("sign in to Discord: %w", err)
	}
	c := &connected{api: api, app: app.ID, bot: me.ID, reads: app.ReadsMessages(), ctx: ctx}
	host := fileHost
	if u, err := url.Parse(b.url); err == nil && b.url != "" {
		host = u.Scheme + "://" + u.Host
	}
	// The address of a file is signed and needs no token. One that is refused
	// has expired.
	c.files = chat.NewDownloads(chat.Discord, host, "", files.ReasonGone)
	if err := api.SetCommands(ctx, app.ID, commands()); err != nil {
		b.log.Warn("set the commands of the Discord bot", "error", err)
	}
	b.use(c)

	st := chat.ConnectionStatus{State: chat.Connected, Name: "@" + me.Username, Installation: app.ID}
	intents := discord.Guilds | discord.GuildMessages | discord.DirectMessages | discord.GuildMessageReactions
	if c.reads {
		intents |= discord.MessageContent
	} else {
		// Asking for it while it is off would end the connection.
		st.Missing = []string{ContentIntent}
	}
	saved := time.Now()
	l := &discord.Listener{Client: api, Intents: intents, Session: b.session(ctx, app.ID, intents), Quiet: b.patience().quiet,
		Up: func() { b.Set(ctx, st) },
		Down: func(err error) {
			broken := st
			broken.State, broken.Error = chat.Failing, err.Error()
			b.log.Warn("the connection to Discord failed", "error", secret.Cause(err))
			b.Set(ctx, broken)
		},
	}
	accepted := false
	l.Handle = func(ctx context.Context, e discord.Event) error {
		took, err := b.event(ctx, c, e)
		accepted = accepted || took
		return err
	}
	l.Moved = func(s discord.Session) {
		if accepted || time.Since(saved) > saveEvery {
			accepted, saved = false, time.Now()
			b.save(ctx, app.ID, intents, s)
		}
	}
	for {
		err := l.Run(ctx)
		b.save(ctx, app.ID, intents, l.Session)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var many discord.TooManyStartsError
		if !errors.As(err, &many) {
			return b.halt(ctx, st, err, time.Time{})
		}
		if err := b.halt(ctx, st, err, many.Until); err != nil {
			return err
		}
	}
}

// halt shows an error that trying again does not change, and waits until the
// settings change or the time has come.
func (b *Bot) halt(ctx context.Context, st chat.ConnectionStatus, why error, until time.Time) error {
	st.State, st.Error = chat.Failing, why.Error()
	b.Set(ctx, st)
	b.log.Warn("the connection to Discord stopped", "error", why)
	var due <-chan time.Time
	if !until.IsZero() {
		t := time.NewTimer(time.Until(until))
		defer t.Stop()
		due = t.C
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-due:
		return nil
	}
}

func commands() []discord.Command {
	server, direct := 0, 1 // where they are offered
	contexts, installs := []int{server, direct}, []int{server}
	return []discord.Command{
		{Name: Command, Type: discord.Slash, Description: "Ask SpaceMate, or propose a task. Only you see the answer.", Contexts: contexts, Installs: installs,
			Options: []discord.Option{{Name: field, Type: discord.Text, Description: "A question, or a command such as: status ORB-42. Empty: what I can do", MaxLength: 4000}}},
		{Name: Shortcut, Type: discord.Shortcut, Contexts: contexts, Installs: installs},
	}
}

// session is where an earlier connection stopped. A session keeps its intents,
// so one with others is of no use.
func (b *Bot) session(ctx context.Context, app string, intents int) (s discord.Session) {
	err := b.st.Read().QueryRowContext(ctx, `SELECT session_id, resume_url, sequence FROM chat_sessions WHERE platform = ? AND installation = ? AND intents = ?`, chat.Discord, app, intents).Scan(&s.ID, &s.URL, &s.Sequence)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			b.log.Warn("read where the Discord events stopped", "error", err)
		}
		return discord.Session{}
	}
	return s
}

func (b *Bot) save(ctx context.Context, app string, intents int, s discord.Session) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := b.st.Tx(ctx, "discord.session", func(tx *sqlitedb.Tx) error {
		if s.ID == "" {
			_, err := tx.ExecContext(ctx, `DELETE FROM chat_sessions WHERE platform = ? AND installation = ?`, chat.Discord, app)
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_sessions (platform, installation, session_id, resume_url, sequence, intents, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (platform, installation) DO UPDATE SET session_id = excluded.session_id, resume_url = excluded.resume_url, sequence = excluded.sequence, intents = excluded.intents, updated_at = excluded.updated_at`,
			chat.Discord, app, s.ID, s.URL, s.Sequence, intents, tx.NowMillis())
		return err
	}); err != nil {
		b.log.Warn("store where the Discord events stopped", "error", err)
	}
}

// event takes what the gateway sends. took says that a request was stored. After
// an error Discord sends the event again.
func (b *Bot) event(ctx context.Context, c *connected, e discord.Event) (took bool, err error) {
	switch e.Name {
	case "MESSAGE_CREATE":
		var m discord.Message
		if err := json.Unmarshal(e.Data, &m); err != nil {
			b.log.Warn("a Discord message cannot be read") // the error may quote it
			return false, nil                              //nolint:nilerr // it would only come again
		}
		took, err = b.message(ctx, c, m)
		return b.unless(ctx, c, m.ID, m.ChannelID, took, err)
	case "MESSAGE_REACTION_ADD":
		var r discord.Reaction
		if err := json.Unmarshal(e.Data, &r); err != nil {
			b.log.Warn("a Discord reaction cannot be read")
			return false, nil //nolint:nilerr // as above
		}
		return b.reaction(ctx, c, r)
	case "INTERACTION_CREATE":
		var i discord.Interaction
		if err := json.Unmarshal(e.Data, &i); err != nil {
			b.log.Warn("a Discord command cannot be read")
			return false, nil //nolint:nilerr // as above
		}
		took, err = b.interaction(ctx, c, i)
		return b.unless(ctx, c, i.ID, i.ChannelID, took, err)
	}
	return false, nil
}

// unless gives up an event that Discord has failed to answer about for too
// long, so that it does not hold up all others for ever. For as long again, an
// event that needs the same answer gets one attempt. These are the only cases in
// which a request is dropped.
func (b *Bot) unless(ctx context.Context, c *connected, event, channel string, took bool, err error) (bool, error) {
	var failed lookupError
	if !errors.As(err, &failed) || ctx.Err() != nil || !broken(failed.err) {
		return took, err
	}
	// Does Discord answer at all? If not, the fault is not with this event.
	soon, cancel := context.WithTimeout(ctx, lookupFor)
	defer cancel()
	_, down := c.api.Me(soon)
	now := time.Now()

	b.mu.Lock()
	defer b.mu.Unlock()
	w := &b.waiting
	if w.event != event {
		*w = stall{event: event}
	}
	if down != nil {
		w.at = time.Time{}
		return took, err
	}
	drop := func() (bool, error) {
		b.log.Warn("a Discord message is dropped: Discord kept failing to say what its channel is", "channel", channel, "status", discord.Status(failed.err))
		return false, nil
	}
	if last, there := b.gaveUp[failed.id]; there && now.Sub(last.at) < b.giveUp {
		return drop()
	}
	if gap := now.Sub(w.at); !w.at.IsZero() && gap <= maxGap {
		w.spent += gap
	}
	w.at = now
	if w.spent < b.giveUp {
		return took, err
	}
	remember(b.gaveUp, failed.id, known[struct{}]{at: now})
	return drop()
}

// broken reports whether an error is a server error or a timeout.
func broken(err error) bool {
	var late interface{ Timeout() bool }
	return discord.Status(err) >= http.StatusInternalServerError || errors.As(err, &late) && late.Timeout()
}

func (b *Bot) patience() (p struct{ quiet, refused time.Duration }) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p.quiet, p.refused = b.quiet, b.refused
	return p
}

// message takes a new message if it is a request.
func (b *Bot) message(ctx context.Context, c *connected, m discord.Message) (took bool, err error) {
	if m.Type != discord.Default && m.Type != discord.Reply || m.WebhookID != "" || m.Author.Bot || m.Author.ID == "" || m.Author.ID == c.bot {
		return false, nil
	}
	private := m.GuildID == ""
	// Nothing in the text of a message is asked for here: only where it is.
	soon, cancel := context.WithTimeout(ctx, lookupFor)
	defer cancel()
	text, mentioned, err := b.address(soon, c, m)
	if err != nil {
		return false, err
	}
	// A reply notifies the bot without a mention in its text.
	replied := m.Referenced != nil && m.Referenced.Author.ID == c.bot && !m.Empty()
	if !private && !mentioned {
		if replied {
			if replied, err = b.repliesCount(soon, c, m); err != nil {
				return false, err
			}
		}
		if !replied {
			return false, b.followUp(ctx, c, m, text)
		}
	}
	if !private {
		// Another person in a thread counts at once, also while theirs waits.
		if _, err := b.chat.FollowUp(ctx, c.thread(m), m.Author.ID, false); err != nil {
			return false, err
		}
	}
	in, ok, err := b.incoming(soon, c, m, text, false)
	if err != nil || !ok {
		return false, err
	}
	// While messages of its thread wait to be read it waits behind them, so
	// that the order stays.
	if !private && b.lanes.Behind(m.ChannelID, func() {
		// Also when the server stops.
		keep, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		if _, err := b.chat.Accept(keep, in); err != nil {
			b.log.Error("store a Discord message", "error", err)
		}
	}) {
		return false, nil
	}
	_, err = b.chat.Accept(ctx, in)
	return err == nil, err
}

// incoming is the request of a message. ok is false when Discord does not show
// the bot where it is.
func (b *Bot) incoming(ctx context.Context, c *connected, m discord.Message, text string, untagged bool) (in chat.Incoming, ok bool, err error) {
	private := m.GuildID == ""
	at := place{channel: m.ChannelID}
	if !private {
		if at, ok, err = b.place(ctx, c, m.GuildID, m.ChannelID); err != nil {
			return in, false, err
		} else if !ok {
			b.log.Info("a Discord message for the bot is in a channel Discord does not show it", "channel", m.ChannelID)
			return in, false, nil
		}
	}
	name := m.Author.Name()
	in = chat.Incoming{Key: "discord:" + c.app + ":" + m.ID, Platform: chat.Discord, Installation: c.app, ChannelID: at.channel, ChannelName: at.name, ThreadID: at.thread, Private: private, Untagged: untagged,
		Person:  spaces.Person{Platform: chat.Discord, Installation: c.app, ExternalID: m.Author.ID, Name: name},
		Message: chat.Message{ID: m.ID, AuthorID: m.Author.ID, AuthorName: name, Kind: chat.Human, Text: b.text(c, m, text, at), At: discord.Time(m.ID), Attached: attached(m)},
		URL:     link(m.GuildID, m.ChannelID, m.ID)}
	if !private && in.ThreadID == "" { // the request starts the thread
		in.ThreadID = m.ID
	}
	in.To = chat.Destination{Installation: c.app, ChannelID: in.ChannelID, ThreadID: in.ThreadID, ReplyTo: m.ID, MentionID: m.Author.ID, MentionName: name, Private: private}
	if r := m.Referenced; r != nil {
		in.Message.ReplyTo = r.ID
		if said, ok := b.said(c, m.GuildID, *r, at); ok {
			in.Supplied = []chat.Message{said}
		}
	}
	in.Command, in.Args = chat.Plain(in.Message.Text)
	if in.Message.Text == "" {
		switch {
		case len(in.Message.Attached) > 0:
			in.Command = "" // the files are the request
		case m.Referenced != nil:
			in.Command, in.Message.Text = "", "(only a mention: help with the message it replies to)"
		case at.thread != "":
			in.Command, in.Message.Text = "", "(only a mention: help with this discussion)"
		default:
			in.Command, in.Message.Text = "help", "(only a mention)"
		}
	}
	if !private {
		in.To.Title = title(in.Message.Text)
	}
	return in, true, nil
}

func (c *connected) thread(m discord.Message) chat.ThreadRef {
	return chat.ThreadRef{Platform: chat.Discord, Installation: c.app, ThreadID: m.ChannelID}
}

// repliesCount reports whether a reply to the bot counts as a mention where
// this one is.
func (b *Bot) repliesCount(ctx context.Context, c *connected, m discord.Message) (bool, error) {
	at, ok, err := b.place(ctx, c, m.GuildID, m.ChannelID)
	if err != nil || !ok {
		return false, err
	}
	bind, ok, err := b.spaces.Resolve(ctx, b.st.Read(), chat.Discord, c.app, at.channel, "")
	return ok && bind.ReplyTriggers, err
}

// followUp takes a message of a server without a mention, which is a request
// only in a thread with one person: see chat.FollowUp. Discord is asked nothing
// about a message outside the threads SpaceMate knows, and the thread is read in
// its lane, so that no other event waits: what waits is lost when the server
// stops.
func (b *Bot) followUp(ctx context.Context, c *connected, m discord.Message, text string) error {
	// Without the intent Discord shows only some of what people write, so
	// nothing changes there.
	read := c.reads && !m.Empty() && !othersMentioned(c, m)
	unread, err := b.chat.FollowUp(ctx, c.thread(m), m.Author.ID, read)
	if err != nil || unread == nil {
		return err
	}
	b.lanes.Unread(m.ChannelID, m.ID, func() {
		ctx := c.ctx
		if !unread.Request(ctx, m.ID, func(ctx context.Context, _, since string) (bool, string, error) { return b.others(ctx, c, m, since) }) {
			return
		}
		soon, cancel := context.WithTimeout(ctx, lookupFor)
		defer cancel()
		in, ok, err := b.incoming(soon, c, m, text, true)
		if err == nil && ok {
			_, err = b.chat.Accept(ctx, in)
		}
		if err != nil && ctx.Err() == nil {
			b.log.Warn("a message without a mention is left alone", "platform", chat.Discord, "error", secret.Cause(err))
		}
	})
	return nil
}

// othersMentioned reports whether a message mentions a person or a group.
func othersMentioned(c *connected, m discord.Message) bool {
	return m.MentionEveryone || len(m.MentionRoles) > 0 ||
		slices.ContainsFunc(m.Mentions, func(u discord.User) bool { return u.ID != c.bot && u.ID != m.Author.ID })
}

// address finds out whether the text of a message is for the bot, and takes the
// mention out. People easily pick the role of the bot, which has its name.
func (b *Bot) address(ctx context.Context, c *connected, m discord.Message) (text string, mentioned bool, err error) {
	marks := []string{}
	if slices.ContainsFunc(m.Mentions, func(u discord.User) bool { return u.ID == c.bot }) {
		marks = append(marks, "<@"+c.bot+">", "<@!"+c.bot+">")
	}
	if len(m.MentionRoles) > 0 && m.GuildID != "" {
		g, _, err := b.guild(ctx, c, m.GuildID)
		if err != nil {
			return "", false, err
		}
		for _, r := range g.Roles {
			if r.Tags.BotID == c.bot && slices.Contains(m.MentionRoles, r.ID) {
				marks = append(marks, "<@&"+r.ID+">")
			}
		}
	}
	text = m.Content
	for _, mark := range marks {
		if strings.Contains(text, mark) {
			mentioned, text = true, strings.ReplaceAll(text, mark, "")
		}
	}
	return strings.TrimSpace(text), mentioned, nil
}

// interaction takes a slash command or a shortcut. Discord wants to hear within
// three seconds that it arrived.
func (b *Bot) interaction(ctx context.Context, c *connected, i discord.Interaction) (took bool, err error) {
	who, target := i.Person(), i.Data.Resolved.Messages[i.Data.TargetID]
	slash := i.Data.Type == discord.Slash && i.Data.Name == Command
	if !i.IsCommand() || who.ID == "" || who.Bot || !slash && (i.Data.Type != discord.Shortcut || i.Data.Name != Shortcut || target.ID == "") {
		return false, nil
	}
	private := i.GuildID == ""
	at := place{channel: i.ChannelID}
	if !private {
		if i.Channel != nil { // it says enough to do without a question
			b.keep(*i.Channel, i.GuildID)
		}
		soon, cancel := context.WithTimeout(ctx, lookupFor)
		defer cancel()
		var ok bool
		if at, ok, err = b.place(soon, c, i.GuildID, i.ChannelID); err != nil {
			return false, err
		} else if !ok {
			b.log.Info("a Discord command is in a channel Discord does not show the bot", "channel", i.ChannelID)
			return false, nil
		}
	}
	in := chat.Incoming{Key: "discord:" + c.app + ":interaction:" + i.ID, Platform: chat.Discord, Installation: c.app, ChannelID: at.channel, ChannelName: at.name, ThreadID: "command:" + i.ID, Private: private,
		Person:  spaces.Person{Platform: chat.Discord, Installation: c.app, ExternalID: who.ID, Name: who.Name()},
		Message: chat.Message{ID: i.ID, AuthorID: who.ID, AuthorName: who.Name(), Kind: chat.Human, At: discord.Time(i.ID)},
		To:      chat.Destination{Installation: c.app, ChannelID: at.channel, ReplyTo: i.ID, MentionID: who.ID, MentionName: who.Name(), Ephemeral: true, Private: private, Interaction: i.ID + "/" + i.Token}}
	if slash {
		in.Message.Text, in.Alone = b.read(c, i.GuildID, nil, strings.TrimSpace(i.Option(field)), at), true
		in.Command, in.Args = chat.Parse(in.Message.Text)
		in.Message.Text = cmp.Or(in.Message.Text, "help")
	} else {
		// A message somebody chose becomes a proposal of whoever chose it.
		in.ThreadID, in.Until, in.Alone = cmp.Or(at.thread, target.ID), target.ID, private
		in.URL = link(i.GuildID, i.ChannelID, target.ID)
		said, _ := b.said(c, i.GuildID, target, at)
		in.Command, in.Args, in.Supplied = chat.FromMessage, said.Text, []chat.Message{said}
		in.Message.Text = "Propose a task from the last message of the discussion, which I selected. The messages before it are only its background."
	}
	if _, err = b.chat.Accept(ctx, in); err != nil {
		return false, err
	}
	b.acknowledge(ctx, c, i)
	return true, nil
}

// acknowledge tells Discord that a command arrived, without holding up the
// events behind it. Discord wants to hear it within three seconds.
func (b *Bot) acknowledge(ctx context.Context, c *connected, i discord.Interaction) {
	// The command is stored, so this goes on when the connection ends.
	soon, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	tell := func() {
		defer cancel()
		if err := c.api.Defer(soon, i.ID, i.Token); err != nil { // the answer goes to a direct message then
			b.log.Warn("tell Discord that a command arrived", "error", err)
		}
	}
	select {
	case b.defers <- struct{}{}:
		go func() {
			defer func() { <-b.defers }()
			tell()
		}()
	default: // too many at once: they wait their turn
		tell()
	}
}

func link(guild, channel, message string) string {
	return site + cmp.Or(guild, "@me") + "/" + channel + "/" + message
}

// place is where a message is: its channel, which a space is connected to, and
// the thread, if it is in one.
type place struct{ channel, thread, name string }

// place looks up a channel. ok is false when Discord does not show it to the
// bot: then there is nobody to answer.
func (b *Bot) place(ctx context.Context, c *connected, guild, id string) (p place, ok bool, err error) {
	ch, ok, err := b.channel(ctx, c, id)
	if err != nil || !ok {
		return p, ok, err
	}
	p.channel = id
	if ch.Thread() {
		p.channel, p.thread = ch.ParentID, id
		if ch, _, err = b.channel(ctx, c, ch.ParentID); err != nil {
			return p, false, err
		}
	}
	g, _, err := b.guild(ctx, c, guild)
	if err != nil {
		return p, false, err
	}
	p.name = "#" + cmp.Or(ch.Name, p.channel)
	if g.Name != "" { // the bot may be on several servers
		p.name += " (" + g.Name + ")"
	}
	return p, true, nil
}

func (b *Bot) channel(ctx context.Context, c *connected, id string) (discord.Channel, bool, error) {
	return look(ctx, b, func() map[string]known[discord.Channel] { return b.channels }, id, c.api.Channel)
}

func (b *Bot) guild(ctx context.Context, c *connected, id string) (discord.Guild, bool, error) {
	return look(ctx, b, func() map[string]known[discord.Guild] { return b.guilds }, id, c.api.Guild)
}

func (b *Bot) keep(ch discord.Channel, guild string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ch.ID != "" && (!ch.Thread() || ch.ParentID != "") {
		ch.GuildID = guild
		remember(b.channels, ch.ID, known[discord.Channel]{ch, true, time.Now()})
	}
}

// look returns what is known, or asks Discord. ok is false when it refused; an
// error says that trying again may help.
func look[T any](ctx context.Context, b *Bot, in func() map[string]known[T], id string, ask func(context.Context, string) (T, error)) (v T, ok bool, err error) {
	b.mu.Lock()
	k, there := in()[id]
	age := time.Duration(nameAge)
	if !k.ok {
		age = b.refused
	}
	b.mu.Unlock()
	if there && time.Since(k.at) < age {
		return k.v, k.ok, nil
	}
	ctx, cancel := context.WithTimeout(ctx, lookupFor)
	defer cancel()
	v, err = ask(ctx, id)
	if s := discord.Status(err); err != nil && s != http.StatusForbidden && s != http.StatusNotFound {
		return v, false, lookupError{id, err}
	}
	b.mu.Lock()
	delete(b.gaveUp, id)
	remember(in(), id, known[T]{v, err == nil, time.Now()})
	b.mu.Unlock()
	return v, err == nil, nil
}

// remember adds to what is known, and forgets something else when that is full.
func remember[T any](m map[string]known[T], id string, k known[T]) {
	if _, there := m[id]; !there && len(m) >= maxKnown {
		for other := range m {
			delete(m, other)
			break
		}
	}
	m[id] = k
}

// seen is what is already known about a channel or server. It asks nothing.
func seen[T any](b *Bot, in func() map[string]known[T], id string) (T, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := in()[id]
	return k.v, k.ok
}

// named is how a text may call the channel it speaks of: by its name only if
// that is where the request is, so that nobody learns of another one this way.
func (b *Bot) named(at place, id string) string {
	if id == at.channel || id == at.thread {
		if ch, ok := seen(b, func() map[string]known[discord.Channel] { return b.channels }, id); ok && ch.Name != "" {
			return "#" + ch.Name
		}
	}
	return "#channel"
}

// Fetch writes a file of a message to w. It comes from Discord's file host and
// from nowhere else, and that never sees the token of the bot.
func (b *Bot) Fetch(ctx context.Context, ref string, w io.Writer) error {
	c, err := b.current()
	if err != nil {
		return err
	}
	return c.files.Get(ctx, ref, w)
}

// attached is what Discord says about the files of a message and of those it
// passes on.
func attached(m discord.Message) []files.Announced {
	out := []files.Announced{}
	for _, a := range m.Attachments {
		out = append(out, files.Announced{ID: a.ID, Name: a.Name, Size: a.Size, Ref: a.URL})
	}
	for _, f := range m.Forwarded {
		out = append(out, attached(f.Message)...)
	}
	return out
}
