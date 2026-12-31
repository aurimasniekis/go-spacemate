package discordbot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/discord"
)

const hidden = "Discord does not show the bot what others wrote, because its " + ContentIntent + " is off"

// said turns a message into one of a discussion. ok is false when it has nothing
// to say, or Discord does not show it: see unseen.
func (b *Bot) said(c *connected, guild string, m discord.Message, at place) (out chat.Message, ok bool) {
	out = chat.Message{ID: m.ID, AuthorID: m.Author.ID, AuthorName: m.Author.Name(), Kind: chat.Human, At: discord.Time(m.ID), Attached: attached(m)}
	if m.Referenced != nil && m.Type == discord.Reply {
		out.ReplyTo = m.Referenced.ID
	}
	switch {
	case m.Author.ID == c.bot:
		out.Kind, out.AuthorName = chat.Assistant, "SpaceMate"
	case m.Author.Bot || m.WebhookID != "":
		out.Kind = chat.Bot
	}
	if !slices.Contains([]int{discord.Default, discord.Reply, discord.CommandAnswer, discord.ShortcutAnswer}, m.Type) || c.unseen(m) {
		return out, false
	}
	m.GuildID = guild
	switch out.Text = b.text(c, m, m.Content, at); {
	case out.Text != "":
	case len(out.Attached) > 0:
		out.Text = chat.OnlyFiles
	default:
		out.Text = "(something without text, such as a sticker or a poll)"
	}
	return out, true
}

// unseen reports whether Discord keeps the content of a message from the bot.
func (c *connected) unseen(m discord.Message) bool {
	return !c.reads && m.Empty() && m.Author.ID != c.bot
}

// person reports whether somebody wrote a message themselves, and not a bot or
// Discord.
func person(m discord.Message) bool {
	return (m.Type == discord.Default || m.Type == discord.Reply) && m.WebhookID == "" && !m.Author.Bot && m.Author.ID != ""
}

// others is a chat.ReadThread for the thread of a message. A person but its
// author may also have written the message the thread was started from, which is
// looked at when all of the thread is read. Discord gives a thread newest first,
// so only a whole reading tells up to where it was read.
func (b *Bot) others(ctx context.Context, c *connected, m discord.Message, since string) (bool, string, error) {
	thread := m.ChannelID
	other := func(o discord.Message) bool { return person(o) && o.Author.ID != c.bot && o.Author.ID != m.Author.ID }
	before, upTo, root, found := "", "", false, false
	for range maxPages {
		list, err := c.api.Messages(ctx, thread, before, discord.PageSize)
		if err != nil {
			return false, "", err
		}
		for _, o := range list {
			if !found {
				found, upTo = true, o.ID // the newest one
			}
			if since != "" && discord.Compare(o.ID, since) <= 0 {
				return false, upTo, nil
			}
			root = root || o.ID == thread // the first post of a forum
			if o.Type == discord.ThreadStarter {
				if o.Referenced == nil {
					return true, "", nil // deleted: nobody knows who wrote it
				}
				root, o = true, *o.Referenced
			}
			if other(o) {
				return true, "", nil
			}
		}
		if len(list) < discord.PageSize {
			switch {
			case !found: // Discord says that with an empty list and not with an error
				return false, "", errors.New("the thread could not be read; the bot may lack the permission Read Message History")
			case root || since != "":
				return false, upTo, nil
			}
			more, err := b.startedByOther(ctx, c, thread, other)
			if err != nil {
				upTo = ""
			}
			return more, upTo, err
		}
		before = list[len(list)-1].ID
	}
	return false, "", errors.New("the thread is too long to read")
}

// startedByOther looks in the channel of a thread for the message it was
// started from.
func (b *Bot) startedByOther(ctx context.Context, c *connected, thread string, other func(discord.Message) bool) (bool, error) {
	ch, ok, err := b.channel(ctx, c, thread)
	if err != nil || !ok {
		return false, cmp.Or(err, errors.New("the thread cannot be seen"))
	}
	m, err := c.api.Message(ctx, ch.ParentID, thread)
	switch {
	case err == nil:
		return other(m), nil
	case !discord.Is(err, discord.UnknownMessage, discord.WrongChannel):
		return false, err
	}
	parent, ok, err := b.channel(ctx, c, ch.ParentID)
	if err != nil || !ok {
		return false, cmp.Or(err, errors.New("the channel of the thread cannot be seen"))
	}
	// A post of a forum always had a first message, so this one is deleted.
	// Elsewhere a thread can be made without one.
	return parent.Forum(), nil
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
	came := func(id string) bool { // with the request, so it is known all the same
		return id == in.Message.ID || slices.ContainsFunc(in.Supplied, func(o chat.Message) bool { return o.ID == id })
	}
	if !c.reads && in.Message.ReplyTo != "" && !came(in.Message.ReplyTo) {
		h.Missing = hidden
	}
	guild, writer := "", ""
	// note looks who wrote in the thread.
	note := func(m discord.Message) {
		if person(m) && m.Author.ID != c.bot && discord.Compare(m.ID, until) <= 0 {
			h.Shared = h.Shared || writer != "" && writer != m.Author.ID
			writer = m.Author.ID
		}
	}
	add := func(m discord.Message) {
		if discord.Compare(m.ID, until) > 0 || slices.ContainsFunc(h.Messages, func(o chat.Message) bool { return o.ID == m.ID }) {
			return
		}
		if c.unseen(m) {
			if !came(m.ID) {
				h.Missing = hidden
			}
			return
		}
		if one, ok := b.said(c, guild, m, place{channel: in.ChannelID, thread: in.ThreadID}); ok {
			h.Messages = append(h.Messages, one)
		}
	}
	defer func() { h.Messages = arrange(h.Messages, in) }()

	if in.Private {
		list, err := c.api.Messages(ctx, in.ChannelID, discord.After(until), recent)
		if err != nil {
			return h, err
		}
		for _, m := range list {
			if discord.Time(m.ID).After(in.Message.At.Add(-rolling)) {
				add(m)
			}
		}
		return h, nil
	}
	if in.ThreadID == until {
		return h, nil // it starts the thread
	}
	if ch, ok, err := b.channel(ctx, c, in.ThreadID); err == nil && ok {
		guild = ch.GuildID
		_, _, _ = b.guild(ctx, c, guild) // for the names of its roles
	}
	before, started, empty := discord.After(until), false, true
	for range maxPages {
		list, err := c.api.Messages(ctx, in.ThreadID, before, discord.PageSize)
		if err != nil {
			return h, err
		}
		for _, m := range list {
			empty = false
			if m.Type == discord.ThreadStarter {
				if started = true; m.Referenced != nil {
					note(*m.Referenced)
					first(*m.Referenced, add)
				} else {
					h.Shared = true // deleted: nobody knows who wrote it
				}
				continue
			}
			note(m)
			add(m)
		}
		if len(list) < discord.PageSize {
			if empty { // Discord says that with an empty list and not with an error
				h.Missing = "the thread could not be read; the bot may lack the permission Read Message History"
				return h, nil
			}
			return h, b.start(ctx, c, in, started, &h, note, add)
		}
		before = list[len(list)-1].ID
	}
	h.Missing = fmt.Sprintf("the thread has more than %d messages", maxPages*discord.PageSize)
	return h, nil
}

// start adds the message a thread was started from. It is not in the thread but
// in its channel.
func (b *Bot) start(ctx context.Context, c *connected, in chat.Incoming, started bool, h *chat.History, note, add func(discord.Message)) error {
	if slices.ContainsFunc(h.Messages, func(m chat.Message) bool { return m.ID == in.ThreadID }) {
		return nil
	}
	m, err := c.api.Message(ctx, in.ChannelID, in.ThreadID)
	switch {
	case err == nil:
		note(m)
		first(m, add)
	case started:
		h.Missing = "the first message of the thread is not there"
	case discord.Is(err, discord.UnknownMessage, discord.WrongChannel):
		// The thread was made without a message.
	default:
		return errors.New("the first message of the thread could not be read")
	}
	return nil
}

// first adds the first message of a thread, with the one it replies to.
func first(m discord.Message, add func(discord.Message)) {
	if m.Referenced != nil && m.Type == discord.Reply {
		add(*m.Referenced)
	}
	add(m)
}

// arrange puts the messages in order, with the request as it was sent and what
// came with it.
func arrange(list []chat.Message, in chat.Incoming) []chat.Message {
	for _, m := range append(slices.Clone(in.Supplied), in.Message) {
		i := slices.IndexFunc(list, func(o chat.Message) bool { return o.ID == m.ID })
		if i < 0 {
			list = append(list, m)
			continue
		}
		if with := list[i].Attached; len(with) > 0 {
			m.Attached = with // its addresses are newer
		}
		list[i] = m
	}
	slices.SortStableFunc(list, func(a, b chat.Message) int { return discord.Compare(a.ID, b.ID) })
	// A long answer is several messages, and is stored under the ID of the first.
	out := list[:0]
	for _, m := range list {
		if n := len(out); n > 0 && m.Kind == chat.Assistant && out[n-1].Kind == chat.Assistant {
			out[n-1].Text += "\n" + m.Text
			out[n-1].Attached = append(out[n-1].Attached, m.Attached...)
			continue
		}
		out = append(out, m)
	}
	return out
}

// Working shows that the bot is typing until ctx ends. After a command Discord
// shows that by itself.
func (b *Bot) Working(ctx context.Context, in chat.Incoming) {
	c, err := b.current()
	if err != nil || in.To.Interaction != "" {
		return
	}
	channel := in.ChannelID
	if in.ThreadID != "" && in.ThreadID != in.Message.ID {
		channel = in.ThreadID
	}
	go func() {
		for ctx.Err() == nil {
			if c.api.Typing(ctx, channel) != nil {
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(typing):
			}
		}
	}()
}
