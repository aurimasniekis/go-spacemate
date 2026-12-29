package discord_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/discord"
	"github.com/aurimasniekis/go-spacemate/internal/discordbot/discordtest"
)

const agent = "DiscordBot (https://example.com, 1)"

func TestErrorsHaveNoAddress(t *testing.T) {
	t.Parallel()
	s := discordtest.New(t)
	c := discord.New(discordtest.Token, s.URL(), agent)
	err := c.Answer(t.Context(), discordtest.App, "a-secret", discord.Post{Content: "x"})
	if discord.Status(err) != http.StatusNotFound || strings.Contains(err.Error(), "a-secret") {
		t.Errorf("%v", err)
	}
	gone := discord.New(discordtest.Token, "http://127.0.0.1:1", agent)
	if err := gone.Answer(t.Context(), discordtest.App, "a-secret", discord.Post{}); err == nil || strings.Contains(err.Error(), "a-secret") {
		t.Errorf("%v", err)
	}
}

func TestWaitsWhenAsked(t *testing.T) {
	t.Parallel()
	s := discordtest.New(t)
	c := discord.New(discordtest.Token, s.URL(), agent)
	s.Limit("GET /users/@me", 0.3)
	began := time.Now()
	if _, err := c.Me(t.Context()); err != nil || time.Since(began) < 300*time.Millisecond {
		t.Errorf("%v after %v", err, time.Since(began))
	}
	s.Limit("GET /users/@me", 60) // that is for whoever asked
	var said *discord.Error
	if _, err := c.Me(t.Context()); !errors.As(err, &said) || said.After != time.Minute {
		t.Errorf("%v", err)
	}
}

func listen(t *testing.T, l *discord.Listener) (result chan error, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	if l.Handle == nil {
		l.Handle = func(context.Context, discord.Event) error { return nil }
	}
	l.Moved = func(discord.Session) {}
	result = make(chan error, 1)
	go func() { result <- l.Run(ctx) }()
	return result, cancel
}

// Down hears once of an outage that lasts, and not of a short one.
func TestOutage(t *testing.T) {
	t.Parallel()
	s := discordtest.New(t)
	ups, downs := make(chan bool, 100), make(chan error, 100)
	l := &discord.Listener{Client: discord.New(discordtest.Token, s.URL(), agent), Quiet: 700 * time.Millisecond, Up: func() { ups <- true }, Down: func(err error) { downs <- err }}
	result, stop := listen(t, l)
	<-ups
	s.Drop(0)
	<-ups
	if len(downs) != 0 {
		t.Errorf("heard of a short outage: %v", <-downs)
	}
	s.Forget()
	s.Fail("GET /gateway/bot", http.StatusBadGateway, 0, -1)
	s.Drop(0)
	select {
	case err := <-downs:
		if err == nil {
			t.Errorf("%v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nobody heard of it")
	}
	s.Fail("GET /gateway/bot", 0, 0, 0)
	select {
	case <-ups:
	case <-time.After(20 * time.Second):
		t.Fatal("it did not come back")
	}
	if len(downs) != 0 {
		t.Error("heard of it twice")
	}
	stop()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("ended with %v", err)
	}
}

// The token goes to Discord's gateway only, whatever a stored address says.
func TestForeignGateway(t *testing.T) {
	t.Parallel()
	s := discordtest.New(t)
	up := make(chan bool, 10)
	l := &discord.Listener{Client: discord.New(discordtest.Token, s.URL(), agent), Session: discord.Session{ID: "old", URL: "wss://gateway.example.com/", Sequence: 7}, Up: func() { up <- true }, Down: func(error) {}}
	result, stop := listen(t, l)
	select {
	case <-up:
	case <-time.After(20 * time.Second):
		t.Fatal("no new session")
	}
	stop()
	<-result
	if n, resumed := s.Sessions(); n != 1 || resumed != 0 {
		t.Errorf("%d new sessions, %d resumed", n, resumed)
	}
}
