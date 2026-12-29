package chat_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

// answers is a platform that hands on what it is told to send.
type answers chan string

func (a answers) Working(context.Context, chat.Incoming) {}
func (a answers) Send(_ context.Context, _ chat.Destination, text string) (string, error) {
	a <- text
	return "", nil
}

// A channel can be for the members of its space only, although the space is
// open to whoever is in a channel. A new Discord channel is, others are not.
func TestMembersOnlyChannel(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.participants()
	said := answers(make(chan string, 1))
	for _, p := range []string{chat.Slack, chat.Telegram, chat.Discord} {
		w.Chat.Register(p, said)
	}
	w.Work()
	n := 0
	ask := func(platform, channel, person, command, args string, private bool) string {
		t.Helper()
		n++
		id := strings.Repeat("i", n)
		in := chat.Incoming{Key: platform + id, Platform: platform, Installation: "1", ChannelID: channel, ChannelName: "#" + channel, ThreadID: id, Command: command, Args: args, Private: private, Alone: true,
			Person: spaces.Person{Platform: platform, Installation: "1", ExternalID: person, Name: person}, Message: chat.Message{ID: id, AuthorName: person, Text: command}, To: chat.Destination{Private: private}}
		if _, err := w.Chat.Accept(t.Context(), in); err != nil {
			t.Fatal(err)
		}
		select {
		case text := <-said:
			return text
		case <-time.After(10 * time.Second):
			t.Fatalf("no answer to %s in %s", command, channel)
			return ""
		}
	}
	channel := func(platform string) (b spaces.Binding) {
		t.Helper()
		var list struct{ Items []spaces.Binding }
		w.admin.Want(200, "GET", "/api/v1/channels", nil, &list)
		for _, b := range list.Items {
			if b.Platform == platform && b.ChannelID == "found" {
				return b
			}
		}
		t.Fatalf("the channel of %s is not known", platform)
		return b
	}
	// save changes a channel; members nil is a client that does not know of it.
	save := func(b spaces.Binding, members any) (out spaces.Binding) {
		t.Helper()
		body := map[string]any{"platform": b.Platform, "installation": b.Installation, "channel_id": b.ChannelID, "name": b.Name, "space_id": w.orbit.ID, "enabled": true,
			"allow_proposals": true, "allow_foreign": false, "reply_triggers": false, "notify": true, "inquiry_access": "board_only"}
		if members != nil {
			body["members_only"] = members
		}
		if b.ID == "" {
			w.admin.Want(201, "POST", "/api/v1/channels", body, &out)
		} else {
			w.admin.Put(200, "/api/v1/channels/"+b.ID, body, &out)
		}
		return out
	}
	const refused, listed = "You cannot use SpaceMate in this channel", "No tasks found."
	expect := func(what, got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Errorf("%s: %q instead of %q", what, got, want)
		}
	}
	for _, p := range []string{chat.Slack, chat.Telegram, chat.Discord} {
		expect(p, ask(p, "found", "stranger", "tasks", "", false), "not connected to a space yet")
		b, want := channel(p), listed
		if p == chat.Discord {
			want = refused
		}
		if closed := p == chat.Discord; *b.MembersOnly != closed {
			t.Errorf("a new channel of %s is for members only: %v", p, *b.MembersOnly)
		}
		save(b, nil)
		expect("a stranger in a new channel of "+p, ask(p, "found", "stranger", "tasks", "", false), want)
		if added := save(spaces.Binding{BindingInput: spaces.BindingInput{Platform: p, Installation: "1", ChannelID: "by-hand"}}, nil); *added.MembersOnly != (p == chat.Discord) {
			t.Errorf("a channel of %s added by hand is for members only: %v", p, *added.MembersOnly)
		}
	}

	var code spaces.LinkCodeAnswer
	w.admin.Want(200, "POST", "/api/v1/me/chat-accounts/codes", nil, &code)
	expect("linking", ask(chat.Discord, "dm", "member", "link", code.Code, true), "now linked")
	expect("a member", ask(chat.Discord, "found", "member", "tasks", "", false), listed)
	expect("a stranger's proposal", ask(chat.Discord, "found", "stranger", "task", "Do it", false), refused)

	b := save(channel(chat.Discord), false)
	expect("a stranger after a manager opened the channel", ask(chat.Discord, "found", "stranger", "tasks", "", false), listed)
	expect("a stranger's proposal there", ask(chat.Discord, "found", "stranger", "task", "Do it", false), "Proposed [ORB-")
	if b = save(b, nil); *b.MembersOnly {
		t.Error("a client that does not know of it closed the channel")
	}
	save(b, true)
	expect("a stranger after it was closed", ask(chat.Discord, "found", "stranger", "tasks", "", false), refused)
	save(channel(chat.Slack), true)
	expect("a stranger in a closed channel of Slack", ask(chat.Slack, "found", "stranger", "tasks", "", false), refused)
}
