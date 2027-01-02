// Package slackbot connects Slack to the conversation service, over Socket
// Mode: the server opens the connection, so it needs no public address.
//
// The rules of a shared channel are here, in code, and no setting turns them
// off: only a new message that mentions the bot is a request, and the next ones
// of its person in a thread that only they write in (see chat.FollowUp). The
// answer goes into the thread, and it starts with a mention of whoever asked.
package slackbot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

const (
	// Command and Shortcut are what the app manifest declares.
	Command  = "/spacemate"
	Shortcut = "create_task"

	pageSize = 200
	maxPages = 50
	recent   = 40 // messages of a direct message
	rolling  = 12 * time.Hour
	nameAge  = time.Hour
	longest  = 30_000 // Slack cuts at 40,000
)

// Scopes are what the bot needs. Without the last two it only cannot show that
// it is working on an answer, or hear a member allow a question.
//
//nolint:gochecknoglobals // read-only
var Scopes = []string{"app_mentions:read", "channels:history", "groups:history", "im:history", "channels:read", "groups:read", "users:read", "chat:write", "commands", FilesScope, ShareScope, "reactions:write", ReactionsScope}

// EmailScope is only needed to link people by their e-mail address.
const EmailScope = "users:read.email"

// Bot is the adapter.
type Bot struct {
	*chat.Connection
	st   *store.Store
	chat *chat.Service
	log  *slog.Logger
	url  string // of the Slack API; empty: the real one
	// lanes hold what waits for a thread to be read.
	lanes *chat.Lanes

	mu    sync.Mutex
	conn  *connected
	names map[string]person
}

type connected struct {
	api *slack.Client
	// uploads has no time limit of its own: a large file may take longer, and
	// each has a deadline.
	uploads                           *slack.Client
	team, enterprise, user, bot, base string
	emails                            bool // link people by their address

	missing []string // permissions
	files   *chat.Downloads
}

type person struct {
	name    string
	email   string // confirmed, and only when people are linked by it
	foreign bool
	bot     bool
	at      time.Time
}

// New returns the adapter and registers it. url replaces the address of
// Slack's API, for tests.
func New(st *store.Store, c *chat.Service, log *slog.Logger, url string) *Bot {
	b := &Bot{Connection: chat.NewConnection(chat.Slack, log), st: st, chat: c, log: log, url: url, lanes: chat.NewLanes(log), names: map[string]person{}}
	c.Register(chat.Slack, b)
	return b
}

// Run keeps the bot connected until ctx ends.
func (b *Bot) Run(ctx context.Context) {
	b.Connection.Run(ctx, b.connect)
	b.lanes.Wait()
}

//nolint:gochecknoglobals // sentinel
var errNotConnected = errors.New("not connected to Slack")

func (b *Bot) current() (*connected, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == nil {
		return nil, errNotConnected
	}
	return b.conn, nil
}

func (b *Bot) connect(ctx context.Context) error {
	cfg, err := settings.Slack.Get(ctx, b.st.Read())
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.conn, b.names = nil, map[string]person{}
	b.mu.Unlock()
	if !cfg.Enabled {
		return chat.ErrOff
	}
	bot, err1 := settings.Slack.Secret(ctx, b.st, "bot_token")
	app, err2 := settings.Slack.Secret(ctx, b.st, "app_token")
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	if bot == "" || app == "" {
		return errors.New("the bot token or the app token is missing")
	}
	b.Set(ctx, chat.ConnectionStatus{State: chat.Connecting})
	opts := []slack.Option{slack.OptionAppLevelToken(app), slack.OptionHTTPClient(&http.Client{Timeout: 30 * time.Second})}
	if b.url != "" {
		opts = append(opts, slack.OptionAPIURL(b.url))
	}
	api := slack.New(bot, opts...)
	// The address of an upload has Slack's host; a redirect could name another.
	slow := slack.OptionHTTPClient(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
	who, err := api.AuthTestContext(ctx)
	if err != nil {
		return fmt.Errorf("sign in to Slack: %w", err)
	}
	c := &connected{api: api, uploads: slack.New(bot, append(slices.Clone(opts), slow)...), team: who.TeamID, enterprise: who.EnterpriseID, user: who.UserID, bot: who.BotID, base: strings.TrimRight(who.URL, "/"), emails: cfg.MatchEmail,
		missing: missing(who.Header.Get("X-OAuth-Scopes"), cfg.MatchEmail)}
	host := fileHost
	if u, err := url.Parse(b.url); err == nil && b.url != "" {
		host = u.Scheme + "://" + u.Host
	}
	c.files = chat.NewDownloads(chat.Slack, host, bot, files.ReasonPermission)
	b.mu.Lock()
	b.conn = c
	b.mu.Unlock()
	st := chat.ConnectionStatus{State: chat.Connected, Name: "@" + who.User + " in " + who.Team, Installation: who.TeamID, Missing: c.missing}

	sock := socketmode.New(api)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- sock.RunContext(ctx) }()
	for {
		select {
		case err := <-ended:
			return err
		case e := <-sock.Events:
			b.event(ctx, c, sock, e, st)
		}
	}
}

func missing(granted string, emails bool) []string {
	out := []string{}
	if granted == "" {
		return out // Slack did not say
	}
	have := strings.Split(strings.ReplaceAll(granted, " ", ""), ",")
	need := Scopes
	if emails {
		need = append(slices.Clone(need), EmailScope)
	}
	for _, s := range need {
		if !slices.Contains(have, s) {
			out = append(out, s)
		}
	}
	return out
}

func (b *Bot) event(ctx context.Context, c *connected, sock *socketmode.Client, e socketmode.Event, st chat.ConnectionStatus) {
	switch e.Type {
	case socketmode.EventTypeConnected:
		b.Set(ctx, st)
		return
	case socketmode.EventTypeConnectionError:
		st.State = chat.Failing
		if d, ok := e.Data.(*slack.ConnectionErrorEvent); ok {
			st.Error = d.Error()
			b.log.Warn("the connection to Slack failed", "error", secret.Cause(d.ErrorObj))
		}
		b.Set(ctx, st)
		return
	}
	if e.Request == nil || e.Request.EnvelopeID == "" {
		return
	}
	ack := func() {
		if err := sock.Ack(*e.Request); err != nil {
			b.log.Warn("acknowledge a Slack event", "error", err)
		}
	}
	var err error
	switch d := e.Data.(type) {
	case slackevents.EventsAPIEvent:
		switch in := d.InnerEvent.Data.(type) {
		case *slackevents.AppMentionEvent:
			err = b.mention(ctx, c, in)
		case *slackevents.MessageEvent:
			if in.ChannelType == "im" {
				err = b.direct(ctx, c, in)
			} else {
				err = b.followUp(ctx, c, in)
			}
		case *slackevents.ReactionAddedEvent:
			err = b.reaction(ctx, c, in)
		}
	case slack.SlashCommand:
		err = b.slash(ctx, c, d)
	case slack.InteractionCallback:
		if d.Type == slack.InteractionTypeMessageAction && d.CallbackID == Shortcut {
			err = b.shortcut(ctx, c, d)
		}
	}
	if err != nil {
		// Not acknowledged: Slack sends it again.
		b.log.Error("store a Slack event", "error", err)
		return
	}
	ack()
}

// mention takes a request of a shared channel. It is stored before it is
// acknowledged, also while messages of its thread wait to be read.
func (b *Bot) mention(ctx context.Context, c *connected, e *slackevents.AppMentionEvent) error {
	// An edit that adds a mention, bots and the bot itself are no requests;
	// neither is a message without the mention, whatever Slack calls it.
	if e.Edited != nil || e.BotID != "" || e.User == "" || e.User == c.user || !strings.Contains(e.Text, "<@"+c.user+">") || strings.HasPrefix(e.Channel, "D") {
		return nil
	}
	thread := e.ThreadTimeStamp
	if thread != "" && thread != e.TimeStamp {
		// Another person in a thread counts at once, also while theirs waits.
		if _, err := b.chat.FollowUp(ctx, c.thread(e.Channel, thread), e.User, false); err != nil {
			return err
		}
	}
	in := b.incoming(ctx, c, e.Channel, e.TimeStamp, thread, e.User, e.UserTeam, e.Text, attached(e.Files), false, false)
	_, err := b.chat.Accept(ctx, in)
	return err
}

func (c *connected) thread(channel, thread string) chat.ThreadRef {
	return chat.ThreadRef{Platform: chat.Slack, Installation: c.team, ChannelID: channel, ThreadID: thread}
}

// written reports whether a message is one that a person wrote, and not one of
// a bot or of Slack.
func written(subtype, bot, user string) bool {
	return slices.Contains([]string{"", "file_share", "thread_broadcast", "me_message"}, subtype) && bot == "" && user != "" && user != "USLACKBOT"
}

// othersMentioned reports whether a text mentions a person or a group.
func othersMentioned(text string) bool {
	return slices.ContainsFunc([]string{"<@", "<!subteam^", "<!here", "<!channel", "<!everyone"}, func(mark string) bool { return strings.Contains(text, mark) })
}

// followUp takes a message of a channel without a mention of the bot. Only in a
// thread with one person it is a request: see chat.FollowUp. A mention comes as
// an event of its own. The thread is read in its lane, so the event is
// acknowledged first: what waits is lost when the server stops.
func (b *Bot) followUp(ctx context.Context, c *connected, e *slackevents.MessageEvent) error {
	thread := e.ThreadTimeStamp
	if e.ChannelType != "channel" && e.ChannelType != "group" || thread == "" || thread == e.TimeStamp ||
		!written(e.SubType, e.BotID, e.User) || e.User == c.user || strings.Contains(e.Text, "<@"+c.user+">") {
		return nil
	}
	var with []files.Announced
	if e.Message != nil {
		if e.Message.Edited != nil {
			return nil
		}
		with = attached(e.Message.Files)
	}
	read := e.SubType != "me_message" && !othersMentioned(e.Text) && (strings.TrimSpace(e.Text) != "" || len(with) > 0)
	unread, err := b.chat.FollowUp(ctx, c.thread(e.Channel, thread), e.User, read)
	if err != nil || unread == nil {
		return err
	}
	b.lanes.Unread(e.Channel+":"+thread, e.TimeStamp, func() {
		if !unread.Request(ctx, e.TimeStamp, func(ctx context.Context, channel, since string) (bool, string, error) {
			return c.others(ctx, channel, thread, e.User, since)
		}) {
			return
		}
		in := b.incoming(ctx, c, e.Channel, e.TimeStamp, thread, e.User, e.UserTeam, e.Text, with, false, true)
		if _, err := b.chat.Accept(ctx, in); err != nil && ctx.Err() == nil {
			b.log.Error("store a Slack event", "error", err)
		}
	})
	return nil
}

// others is a chat.ReadThread. Slack gives a thread oldest first, so what was
// read counts even if a later page fails. When Slack asks to wait it does, as
// long as the reading may take.
func (c *connected) others(ctx context.Context, channel, thread, author, since string) (bool, string, error) {
	cursor, upTo := "", ""
	for range maxPages {
		var list []slack.Message
		var more bool
		var next string
		var err error
		for {
			list, more, next, err = c.api.GetConversationRepliesContext(ctx, &slack.GetConversationRepliesParameters{ChannelID: channel, Timestamp: thread, Oldest: since, Cursor: cursor, Limit: pageSize})
			var limit *slack.RateLimitedError
			if !errors.As(err, &limit) {
				break
			}
			if end, ok := ctx.Deadline(); ok && time.Until(end) < limit.RetryAfter+time.Second {
				break
			}
			select {
			case <-ctx.Done():
				return false, upTo, ctx.Err()
			case <-time.After(limit.RetryAfter):
			}
		}
		if err != nil {
			return false, upTo, err
		}
		if len(list) == 0 && cursor == "" {
			return false, "", errors.New("there is no such thread")
		}
		for _, m := range list {
			// Of a deleted first message nobody knows who wrote it.
			if m.SubType == "tombstone" || written(m.SubType, m.BotID, m.User) && m.User != c.user && m.User != author {
				return true, "", nil
			}
		}
		if len(list) > 0 {
			upTo = max(upTo, list[len(list)-1].Timestamp)
		}
		if !more || next == "" {
			return false, upTo, nil
		}
		cursor = next
	}
	return false, upTo, errors.New("the thread is too long to read")
}

// direct takes a direct message.
func (b *Bot) direct(ctx context.Context, c *connected, e *slackevents.MessageEvent) error {
	if e.ChannelType != "im" || e.SubType != "" && e.SubType != "file_share" || e.BotID != "" || e.User == "" || e.User == c.user || e.User == "USLACKBOT" {
		return nil
	}
	var with []files.Announced
	if e.Message != nil {
		if e.Message.Edited != nil {
			return nil
		}
		with = attached(e.Message.Files)
	}
	_, err := b.chat.Accept(ctx, b.incoming(ctx, c, e.Channel, e.TimeStamp, e.ThreadTimeStamp, e.User, e.UserTeam, e.Text, with, true, false))
	return err
}

// incoming is the request of a message.
func (b *Bot) incoming(ctx context.Context, c *connected, channel, ts, thread, user, team, text string, with []files.Announced, private, untagged bool) chat.Incoming {
	p := b.person(ctx, c, user, team)
	in := chat.Incoming{Key: "slack:" + c.team + ":" + channel + ":" + ts, Platform: chat.Slack, Installation: c.team, ChannelID: channel, ThreadID: thread, Private: private, Untagged: untagged,
		Person:  spaces.Person{Platform: chat.Slack, Installation: c.team, ExternalID: user, Name: p.name, Foreign: p.foreign, Email: p.email},
		Message: chat.Message{ID: ts, AuthorID: user, AuthorName: p.name, Kind: chat.Human, Text: b.read(ctx, c, strings.TrimSpace(strings.ReplaceAll(text, "<@"+c.user+">", ""))), At: when(ts), Attached: with},
		To:      chat.Destination{Installation: c.team, ChannelID: channel, ThreadID: thread, MentionID: user, MentionName: p.name, Private: private}}
	in.URL = c.link(channel, ts, thread)
	in.Command, in.Args = chat.Plain(in.Message.Text)
	if !private {
		in.ChannelName = b.channel(ctx, c, channel)
		if thread == "" { // the request starts the thread
			in.ThreadID, in.To.ThreadID = ts, ts
		}
	}
	// Slack's documentation does not say that a mention names its files.
	in.Unsure = !private && !untagged && len(with) == 0
	if in.Message.Text == "" && len(with) > 0 {
		in.Command = "" // the files are the request
	} else if in.Message.Text == "" {
		in.Command, in.Message.Text = "help", "(only a mention)"
		if in.ThreadID != ts && !private { // "@SpaceMate" below a discussion means: look at this
			in.Command, in.Message.Text = "", "(only a mention: help with this discussion)"
		}
	}
	return in
}

func (b *Bot) slash(ctx context.Context, c *connected, d slack.SlashCommand) error {
	if d.Command != Command {
		return nil
	}
	p := b.person(ctx, c, d.UserID, d.TeamID)
	in := b.alone(c, "command:"+d.TriggerID, d.ChannelID, d.UserID, p)
	in.ChannelName = d.ChannelName
	in.Message.Text = b.read(ctx, c, d.Text)
	in.Command, in.Args = chat.Parse(in.Message.Text)
	in.Alone = true
	if in.Message.Text == "" {
		in.Message.Text = "help"
	}
	_, err := b.chat.Accept(ctx, in)
	return err
}

// shortcut turns a message somebody chose into a proposal of whoever chose it.
func (b *Bot) shortcut(ctx context.Context, c *connected, d slack.InteractionCallback) error {
	p := b.person(ctx, c, d.User.ID, d.User.TeamID)
	in := b.alone(c, "shortcut:"+d.TriggerID, d.Channel.ID, d.User.ID, p)
	in.ChannelName = d.Channel.Name
	in.ThreadID = d.Message.ThreadTimestamp
	if in.ThreadID == "" {
		in.ThreadID = d.Message.Timestamp
	}
	in.Until = d.Message.Timestamp
	in.URL = c.link(d.Channel.ID, d.Message.Timestamp, d.Message.ThreadTimestamp)
	in.Command, in.Args = chat.FromMessage, b.read(ctx, c, d.Message.Text)
	in.Message.Text = "Propose a task from the last message of the discussion, which I selected. The messages before it are only its background."
	in.Supplied = []chat.Message{b.message(ctx, c, d.Message.Msg)}
	in.Alone = in.Private // a conversation the bot is not in: all it has is the message
	_, err := b.chat.Accept(ctx, in)
	return err
}

// alone is a request that is not a message, so only its person sees the
// answer.
func (b *Bot) alone(c *connected, id, channel, user string, p person) chat.Incoming {
	private := strings.HasPrefix(channel, "D")
	in := chat.Incoming{Key: "slack:" + c.team + ":" + id, Platform: chat.Slack, Installation: c.team, ChannelID: channel, ThreadID: id, Private: private,
		Person:  spaces.Person{Platform: chat.Slack, Installation: c.team, ExternalID: user, Name: p.name, Foreign: p.foreign, Email: p.email},
		Message: chat.Message{ID: id, AuthorID: user, AuthorName: p.name, Kind: chat.Human, At: time.Now().UTC()},
		To:      chat.Destination{Installation: c.team, ChannelID: channel, MentionID: user, MentionName: p.name, Ephemeral: true}}
	if private { // it may be a conversation of two other people
		in.To = chat.Destination{Installation: c.team, ChannelID: user, MentionID: user, MentionName: p.name, Private: true}
	}
	return in
}

func (c *connected) link(channel, ts, thread string) string {
	if c.base == "" {
		return ""
	}
	u := c.base + "/archives/" + channel + "/p" + strings.ReplaceAll(ts, ".", "")
	if thread != "" && thread != ts {
		u += "?thread_ts=" + thread + "&cid=" + channel
	}
	return u
}

func when(ts string) time.Time {
	sec, frac, _ := strings.Cut(ts, ".")
	s, err := strconv.ParseInt(sec, 10, 64)
	if err != nil {
		return time.Now().UTC()
	}
	us, _ := strconv.ParseInt((frac + "000000")[:6], 10, 64)
	return time.Unix(s, us*1000).UTC()
}

// person looks up who a user is. Whoever cannot be looked up counts as
// somebody of another organization.
func (b *Bot) person(ctx context.Context, c *connected, id, team string) person {
	b.mu.Lock()
	p, ok := b.names[id]
	b.mu.Unlock()
	if ok && time.Since(p.at) < nameAge {
		return p
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	u, err := c.api.GetUserInfoContext(ctx, id)
	if err != nil {
		b.log.Warn("look up a Slack user", "error", err)
		return person{name: id, foreign: team == "" || team != c.team}
	}
	p = person{name: u.Profile.DisplayName, at: time.Now(), bot: u.IsBot, foreign: u.IsStranger || u.TeamID != c.team && (c.enterprise == "" || u.Enterprise.EnterpriseID != c.enterprise)}
	if c.emails && u.IsEmailConfirmed && !u.IsBot && !p.foreign {
		p.email = u.Profile.Email
	}
	for _, n := range []string{u.RealName, u.Name, id} {
		if p.name == "" {
			p.name = n
		}
	}
	b.mu.Lock()
	b.names[id] = p
	b.mu.Unlock()
	return p
}

func (b *Bot) channel(ctx context.Context, c *connected, id string) string {
	b.mu.Lock()
	p, ok := b.names[id]
	b.mu.Unlock()
	if ok && time.Since(p.at) < nameAge {
		return p.name
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	ch, err := c.api.GetConversationInfoContext(ctx, &slack.GetConversationInfoInput{ChannelID: id})
	if err != nil {
		return id
	}
	b.mu.Lock()
	b.names[id] = person{name: "#" + ch.Name, at: time.Now()}
	b.mu.Unlock()
	return "#" + ch.Name
}

func (b *Bot) message(ctx context.Context, c *connected, m slack.Msg) chat.Message {
	out := chat.Message{ID: m.Timestamp, AuthorID: m.User, Kind: chat.Human, Text: b.read(ctx, c, m.Text), At: when(m.Timestamp), Attached: attached(m.Files)}
	if out.Text == "" && len(out.Attached) > 0 {
		out.Text = chat.OnlyFiles
	}
	switch {
	case m.User == c.user || m.BotID != "" && m.BotID == c.bot:
		out.Kind, out.AuthorName = chat.Assistant, "SpaceMate"
	case m.BotID != "" || m.SubType == "bot_message":
		out.Kind, out.AuthorName = chat.Bot, m.Username
		if out.AuthorID == "" {
			out.AuthorID = m.BotID
		}
	default:
		out.AuthorName = b.person(ctx, c, m.User, m.Team).name
	}
	return out
}

// History reads the thread of a request up to and including it, page by page.
func (b *Bot) History(ctx context.Context, in chat.Incoming) (h chat.History, err error) {
	c, err := b.current()
	if err != nil {
		return h, err
	}
	until := in.Until
	if until == "" {
		until = in.Message.ID
	}
	writer := ""
	add := func(list []slack.Message) {
		for _, m := range list {
			if m.Timestamp <= until && (m.SubType == "tombstone" || written(m.SubType, m.BotID, m.User) && m.User != c.user) {
				h.Shared = h.Shared || m.SubType == "tombstone" || writer != "" && writer != m.User
				writer = m.User
			}
			// Slack pads neither part of a timestamp differently, so text
			// compares as time does. What came later does not count.
			skip := m.SubType != "" && !slices.Contains([]string{"bot_message", "file_share", "thread_broadcast", "me_message"}, m.SubType)
			if !skip && m.Timestamp <= until && !slices.ContainsFunc(h.Messages, func(o chat.Message) bool { return o.ID == m.Timestamp }) {
				h.Messages = append(h.Messages, b.message(ctx, c, m.Msg))
			}
		}
	}
	defer func() {
		slices.SortStableFunc(h.Messages, func(a, b chat.Message) int { return strings.Compare(a.ID, b.ID) })
		i := slices.IndexFunc(h.Messages, func(m chat.Message) bool { return m.ID == in.Message.ID })
		if i < 0 {
			h.Messages = append(h.Messages, in.Message)
		} else {
			// As it was sent, not as it was edited since. The event may not have
			// named its files.
			with := h.Messages[i].Attached
			h.Messages[i] = in.Message
			h.Messages[i].Attached = with
		}
	}()
	switch {
	case in.Private && in.ThreadID == "":
		res, err := again(ctx, func() (*slack.GetConversationHistoryResponse, error) {
			return c.api.GetConversationHistoryContext(ctx, &slack.GetConversationHistoryParameters{ChannelID: in.ChannelID, Latest: until, Inclusive: true, Limit: recent,
				Oldest: strconv.FormatInt(in.Message.At.Add(-rolling).Unix(), 10) + ".000000"})
		})
		if err != nil {
			return h, err
		}
		add(res.Messages)
		return h, nil
	case in.ThreadID == in.Message.ID && !in.Unsure:
		return h, nil // the request starts the thread
	case in.ThreadID == in.Message.ID:
		// Only to look for files. The request is complete without that.
		res, err := again(ctx, func() (*slack.GetConversationHistoryResponse, error) {
			return c.api.GetConversationHistoryContext(ctx, &slack.GetConversationHistoryParameters{ChannelID: in.ChannelID, Latest: until, Oldest: until, Inclusive: true, Limit: 1})
		})
		if err != nil {
			b.log.Warn("look for the files of a mention", "error", err)
			return h, nil
		}
		add(res.Messages)
		return h, nil
	}
	cursor := ""
	for range maxPages {
		type page struct {
			list []slack.Message
			more bool
			next string
		}
		p, err := again(ctx, func() (p page, err error) {
			p.list, p.more, p.next, err = c.api.GetConversationRepliesContext(ctx, &slack.GetConversationRepliesParameters{ChannelID: in.ChannelID, Timestamp: in.ThreadID, Cursor: cursor,
				Latest: until, Inclusive: true, Limit: pageSize})
			return p, err
		})
		if err != nil {
			return h, err
		}
		add(p.list)
		if !p.more || p.next == "" {
			if len(h.Messages) == 0 || h.Messages[0].ID != in.ThreadID {
				h.Missing = "the first message of the thread is not there"
			}
			return h, nil
		}
		cursor = p.next
	}
	h.Missing = fmt.Sprintf("the thread has more than %d messages", len(h.Messages))
	return h, nil
}

// again waits when Slack asks to, as long as the request may take.
func again[T any](ctx context.Context, f func() (T, error)) (T, error) {
	for range 3 {
		v, err := f()
		var limit *slack.RateLimitedError
		if !errors.As(err, &limit) {
			return v, err
		}
		if end, ok := ctx.Deadline(); ok && time.Until(end) < limit.RetryAfter+10*time.Second {
			return v, err
		}
		select {
		case <-ctx.Done():
			return v, ctx.Err()
		case <-time.After(limit.RetryAfter):
		}
	}
	return f()
}

// Working marks the request with a reaction. Without the permission for it
// nothing happens.
func (b *Bot) Working(ctx context.Context, in chat.Incoming) {
	if in.To.Ephemeral || in.Until != "" || in.Alone {
		return
	}
	if c, err := b.current(); err == nil {
		_ = c.api.AddReactionContext(ctx, "eyes", slack.NewRefToMessage(in.ChannelID, in.Message.ID))
	}
}

// Send posts Markdown. In a channel it goes into the thread and starts with a
// mention of the person it is for, and mentions nobody else: everything a
// mention could be made of is escaped.
func (b *Bot) Send(ctx context.Context, to chat.Destination, markdown string) (string, error) {
	id, _, err := b.SendTo(ctx, to, markdown)
	return id, err
}

// SendTo is Send, and says which channel it went to. That of a direct message is
// not known before, and files need it.
func (b *Bot) SendTo(ctx context.Context, to chat.Destination, markdown string) (id, channel string, err error) {
	c, err := b.current()
	if err != nil {
		return "", "", chat.RetryError{Err: err} // nothing was sent
	}
	if to.Installation != c.team {
		return "", "", chat.PermanentError{Err: errors.New("the workspace is not the connected one")}
	}
	if !to.Private && !to.Ephemeral && to.ThreadID == "" {
		return "", "", chat.PermanentError{Err: errors.New("a channel message without a thread")}
	}
	text := format(markdown)
	if r := []rune(text); len(r) > longest {
		text = string(r[:longest]) + " …"
	}
	if !to.Private && !to.Ephemeral {
		text = "<@" + to.MentionID + "> " + text
	}
	opts := []slack.MsgOption{slack.MsgOptionText(text, false), slack.MsgOptionDisableLinkUnfurl(), slack.MsgOptionDisableMediaUnfurl(), slack.MsgOptionParse(false), slack.MsgOptionLinkNames(false)}
	if to.Ephemeral {
		_, err := c.api.PostEphemeralContext(ctx, to.ChannelID, to.MentionID, opts...)
		var refused slack.SlackErrorResponse
		if !errors.As(err, &refused) || refused.Err != "channel_not_found" && refused.Err != "not_in_channel" {
			return "", "", failure(err)
		}
		// The bot is not in the channel: say it in a direct message.
		to.ChannelID = to.MentionID
	} else if to.ThreadID != "" {
		opts = append(opts, slack.MsgOptionTS(to.ThreadID)) // never broadcast to the channel
	}
	channel, id, err = c.api.PostMessageContext(ctx, to.ChannelID, opts...)
	return id, channel, failure(err)
}

func failure(err error) error {
	if err == nil {
		return nil
	}
	var limit *slack.RateLimitedError
	if errors.As(err, &limit) {
		return chat.RetryError{Err: err, After: limit.RetryAfter}
	}
	var refused slack.SlackErrorResponse
	if errors.As(err, &refused) && !slices.Contains([]string{"internal_error", "fatal_error", "service_unavailable", "request_timeout", "ratelimited", "team_added_to_org"}, refused.Err) {
		return chat.PermanentError{Err: err}
	}
	return err
}
