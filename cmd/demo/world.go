package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/slackbot/slacktest"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

// Spaces of the pretended SpaceMan.
const (
	orbit  = "spc_01demo0rb1t000000000000000"
	harbor = "spc_01demoharb0r00000000000000"
	atlas  = "spc_01demoat1as000000000000000"
)

// world is what is outside the server: a SpaceMan, a Slack workspace and a
// Claude, all pretended. Nothing of the demo leaves the computer.
type world struct {
	spaceman *spacemantest.Fake
	manURL   string
	slack    *slacktest.Server
	brain    *scripted
	stop     func()
}

func newWorld(ctx context.Context) (*world, error) {
	now := time.Now()
	w := &world{brain: &scripted{}, spaceman: spacemantest.New(
		spacemantest.Space{ID: orbit, Slug: "orbit", Name: "Orbit", Description: "Personal capture and planning: tasks, notes and reminders.", State: "active", UpdatedAt: now},
		spacemantest.Space{ID: harbor, Slug: "harbor", Name: "Harbor", Description: "Internal deployment portal.", State: "active", UpdatedAt: now},
		spacemantest.Space{ID: atlas, Slug: "atlas", Name: "Atlas", Description: "Search over documents.", State: "active", UpdatedAt: now},
	)}
	w.spaceman.File(orbit, "lead", "docs/overview.md", "# Orbit\n\nOrbit captures tasks, notes and reminders on the phone and the web.\n\nItems are synced every 30 seconds. Offline changes are kept on the phone and sent when it is back online.\n")
	w.spaceman.File(orbit, "lead", "docs/exports.md", "# Exports\n\nOrbit exports items as JSON. CSV is not supported yet.\n\nAn export holds at most 10,000 items.\n")
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: w.spaceman.Handler(), ReadHeaderTimeout: requestTimeout}
	go func() { _ = srv.Serve(l) }()
	w.manURL = "http://" + l.Addr().String()
	w.slack = slacktest.Start()
	w.stop = func() { _ = srv.Close(); w.slack.Close() }
	w.brain.Think(answer)
	return w, nil
}

// scripted is a Claude that knows a handful of answers. Its tools are the real
// ones, so what it says about the board is true. It writes word by word.
type scripted struct{ apptest.Brain }

func (s *scripted) Ask(ctx context.Context, cfg settings.AssistantValues, job chat.Job) (chat.Answer, error) {
	if out := job.OnText; out != nil {
		job.OnText = func(text string) {
			for _, word := range strings.SplitAfter(text, " ") {
				select {
				case <-ctx.Done():
					return
				case <-time.After(20 * time.Millisecond):
					out(word)
				}
			}
		}
	}
	a, err := s.Brain.Ask(ctx, cfg, job)
	a.Model = "scripted"
	return a, err
}

func answer(t *apptest.Turn) string {
	_, last, _ := strings.Cut(t.Prompt, "The current request, which you answer:\n")
	var m struct{ Text string }
	_ = json.Unmarshal([]byte(strings.TrimSpace(last)), &m)
	text := strings.ToLower(m.Text)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(text, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("ask the space"):
		question := "How long are changes kept that were made offline?"
		if has("schedule") {
			question = "Can an export be scheduled to run every week?"
		}
		t.Call("ask_project", map[string]any{"question": question})
		return "The documents I may read do not say."
	case has("print") && has("propose"):
		key := t.Propose("Print a list", "Somebody wants a list on paper, to take along.\n\n**Wanted**\n\n- Print in the menu of a list")
		if strings.HasPrefix(key, "error") {
			return "I could not propose it: " + key
		}
		return "I proposed **" + key + ": Print a list**. A reviewer looks at it next."
	case has("csv") && has("propose", "task", "write"):
		key := t.Propose("Export items as CSV", "People want to open their items in a spreadsheet. Today Orbit only exports JSON.\n\n**Wanted**\n\n- A choice between JSON and CSV when exporting\n- One row for each item, labels in a column of their own\n\n**Open question**\n\nWhich separator do people with a comma as decimal sign expect?")
		if strings.HasPrefix(key, "error") {
			return "I could not propose it: " + key
		}
		return "I proposed **" + key + ": Export items as CSV**. A reviewer looks at it next. I left one question open: which separator to use where the comma is the decimal sign."
	case has("csv", "export"):
		t.Call("search_space_knowledge", map[string]any{"question": "exports CSV"})
		return "Not yet. Orbit exports items as **JSON**, at most 10,000 at a time, and CSV is not supported (source: `lead/docs/exports.md`).\n\nIf you want it, say so and I write a proposal."
	case has("sync", "offline"):
		t.Call("search_space_knowledge", map[string]any{"question": "sync offline"})
		return "Items are synced every 30 seconds. Changes you make offline stay on the phone and are sent when it is back online (source: `lead/docs/overview.md`)."
	case has("worked on", "status", "progress"):
		return status(t)
	default:
		return "This demo has no Claude, only a few prepared answers. Ask about *CSV exports*, *offline sync* or *what is being worked on*. `make demo DEMO_FLAGS=-claude` answers with the Claude Code of this computer."
	}
}

func status(t *apptest.Turn) string {
	var out struct {
		InSpaceMan []struct {
			Key, Title string
			Upstream   string `json:"upstream_state"`
		} `json:"in_spaceman"`
	}
	if json.Unmarshal([]byte(t.Call("get_project_status", nil)), &out) != nil || len(out.InSpaceMan) == 0 {
		return "SpaceMan has no task of this space right now."
	}
	var b strings.Builder
	b.WriteString("SpaceMan has these tasks:\n\n")
	for _, x := range out.InSpaceMan {
		fmt.Fprintf(&b, "- **%s** %s: %s\n", x.Key, x.Title, strings.ReplaceAll(x.Upstream, "_", " "))
	}
	return b.String()
}
