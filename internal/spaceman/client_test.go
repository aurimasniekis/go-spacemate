package spaceman_test

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

// TestContract holds for the stand-in and, when the environment names one, for
// a real SpaceMan with two tokens as docs/spaceman-integration.md describes:
//
//	SPACEMATE_TEST_SPACEMAN_URL, _READ_TOKEN, _INBOX_TOKEN, _SPACE
//
// It files one inbox item there, so point it at a SpaceMan made for tests.
func TestContract(t *testing.T) {
	t.Run("stand-in", func(t *testing.T) {
		const space = "spc_01m9d27ymwed59kcc8p0yftccw"
		f := spacemantest.New(spacemantest.Space{ID: space, Slug: "orbit", Name: "Orbit", State: "active"})
		contract(t, f.Serve(t), spacemantest.ReadToken, spacemantest.InboxToken, space)
	})
	t.Run("real", func(t *testing.T) {
		url := os.Getenv("SPACEMATE_TEST_SPACEMAN_URL")
		if url == "" {
			t.Skip("SPACEMATE_TEST_SPACEMAN_URL is not set")
		}
		contract(t, url, os.Getenv("SPACEMATE_TEST_SPACEMAN_READ_TOKEN"), os.Getenv("SPACEMATE_TEST_SPACEMAN_INBOX_TOKEN"), os.Getenv("SPACEMATE_TEST_SPACEMAN_SPACE"))
	})
}

func contract(t *testing.T, url, readToken, inboxToken, space string) {
	ctx := t.Context()
	read, inbox := spaceman.New(url, readToken), spaceman.New(url, inboxToken)
	list, err := read.Spaces(ctx)
	if err != nil || !slices.ContainsFunc(list, func(s spaceman.Space) bool { return s.ID == space && s.Slug != "" && s.State == "active" }) {
		t.Fatalf("spaces: %+v, %v", list, err)
	}
	if s, err := read.Space(ctx, space); err != nil || s.ID != space {
		t.Errorf("space: %+v, %v", s, err)
	}
	if _, err := read.MemoryRoles(ctx, space); err != nil {
		t.Errorf("memory roles: %v", err)
	}
	if _, err := read.CreateInboxItem(ctx, space, "never-created", spaceman.NewInboxItem{Title: "no", ContentType: "text/markdown", Urgency: "low"}); spaceman.Status(err) != 403 {
		t.Errorf("the reading token filed an item: %v", err)
	}
	if _, err := spaceman.New(url, "spaceman_at_wrong").Spaces(ctx); spaceman.Status(err) != 401 {
		t.Errorf("a wrong token: %v", err)
	}
	correlation := "spacemate:contract:" + time.Now().UTC().Format("20060102T150405.000000000")
	since := time.Now().Add(-time.Hour)
	if it, err := inbox.FindInboxItem(ctx, space, correlation, since); it != nil || err != nil {
		t.Fatalf("found before it exists: %+v, %v", it, err)
	}
	in := spaceman.NewInboxItem{Title: "Contract test", Body: "Made by SpaceMate's contract test.", ContentType: "text/markdown", Urgency: "low", CorrelationID: correlation}
	first, err := inbox.CreateInboxItem(ctx, space, correlation, in)
	if err != nil || first.Status != "new" || first.CorrelationID != correlation {
		t.Fatalf("created %+v, %v", first, err)
	}
	again, err := inbox.CreateInboxItem(ctx, space, correlation, in)
	if err != nil || again.ID != first.ID {
		t.Errorf("a repeated key made %q after %q, %v", again.ID, first.ID, err)
	}
	in.Title = "Something else"
	if _, err := inbox.CreateInboxItem(ctx, space, correlation, in); spaceman.Status(err) != 409 && spaceman.Status(err) != 422 {
		t.Errorf("the key of another request: %v", err)
	}
	if it, err := inbox.FindInboxItem(ctx, space, correlation, since); err != nil || it == nil || it.ID != first.ID {
		t.Errorf("found %+v, %v", it, err)
	}
	if it, err := inbox.InboxItem(ctx, space, first.ID); err != nil || it.ID != first.ID {
		t.Errorf("item: %+v, %v", it, err)
	}
	if _, err := inbox.InboxItem(ctx, space, "inb_00000000000000000000000000"); spaceman.Status(err) != 404 {
		t.Errorf("an unknown item: %v", err)
	}
}

func TestNotSent(t *testing.T) {
	_, err := spaceman.New("http://127.0.0.1:1", "x").Spaces(t.Context())
	if !spaceman.NotSent(err) {
		t.Errorf("a refused connection may have been received: %v", err)
	}
}
