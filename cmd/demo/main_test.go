package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"testing"
)

// The demo data still fits the API, and every page has something to show.
func TestDemo(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	filled := false
	err = serve(ctx, l, slog.New(slog.DiscardHandler), false, func(url string) {
		defer stop()
		filled = true
		for _, p := range people {
			if got := (site{"http://" + l.Addr().String(), url}).signIn(ctx, p.username).err; (got != nil) != p.disabled {
				t.Errorf("sign in as %s: %v", p.username, got)
			}
		}
		admin := site{"http://" + l.Addr().String(), url}.signIn(ctx, "admin")
		for path, atLeast := range map[string]int{
			"/users": len(people), "/webhooks": 2, "/webhook-deliveries": 1, "/auth/tokens": 2, "/auth/sessions": 1, "/mcp-activity": 3, "/audit-events": 10,
			"/spaces": 2, "/tasks": 10, "/conversations": 1, "/channels": 2, "/activity": 10,
		} {
			var body json.RawMessage
			admin.send(http.MethodGet, path, "", nil, &body)
			// Short lists come as they are, those with pages as items.
			var items []any
			if json.Unmarshal(body, &items) != nil {
				var page struct {
					Items []any `json:"items"`
				}
				_ = json.Unmarshal(body, &page)
				items = page.Items
			}
			if len(items) < atLeast {
				t.Errorf("%s has %d, want at least %d", path, len(items), atLeast)
			}
		}
		mara := site{"http://" + l.Addr().String(), url}.signIn(ctx, "mara")
		var told struct{ Items []any }
		mara.get("/notifications", &told)
		if len(told.Items) == 0 {
			t.Error("the reviewer was told nothing")
		}
		type detail struct {
			Files     []any
			Submitted struct{ Files []struct{ Uploaded bool } }
			Result    struct{ Text string }
		}
		var done, running detail
		mara.get("/tasks/ORB-1", &done)
		mara.get("/tasks/ORB-2", &running)
		if done.Result.Text == "" || len(running.Files) != 2 || len(running.Submitted.Files) != 2 || !running.Submitted.Files[1].Uploaded {
			t.Errorf("a result: %+v, and files: %+v", done, running)
		}
		tomas := site{"http://" + l.Addr().String(), url}.signIn(ctx, "tomas")
		var talks struct{ Items []struct{ ID string } }
		var talk struct{ Messages []struct{ Files []any } }
		tomas.get("/conversations", &talks)
		if tomas.err == nil {
			tomas.get("/conversations/"+talks.Items[0].ID, &talk)
		}
		if tomas.err != nil || len(talk.Messages[0].Files) != 2 {
			t.Errorf("a conversation with files: %+v, %v", talk, tomas.err)
		}
		if err := errors.Join(admin.err, mara.err); err != nil {
			t.Error(err)
		}
	})
	if err != nil || !filled {
		t.Fatalf("filled %v: %v", filled, err)
	}
}
