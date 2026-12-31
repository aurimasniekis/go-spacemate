package app

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/health"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/httpapi"
	"github.com/aurimasniekis/go-spacemate/internal/identity"
	"github.com/aurimasniekis/go-spacemate/internal/modules"
	"github.com/aurimasniekis/go-spacemate/internal/publish"
	"github.com/aurimasniekis/go-spacemate/internal/scheduler"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// platforms is the part of the server that talks to the chat platforms.
func (a *App) platforms() modules.Module {
	links := []*chat.Connection{a.Slack.Connection, a.Telegram.Connection, a.Discord.Connection}
	check := func(c *chat.Connection) health.Check {
		return health.Check{Name: c.Status().Platform, Func: func(context.Context) error {
			if st := c.Status(); st.State == chat.Failing {
				return errors.New(st.Error)
			}
			return nil
		}}
	}
	checks := []health.Check{{Name: "spaceman", Func: a.spaceman.check}}
	for _, c := range links {
		c.Changed = a.integration
		checks = append(checks, check(c))
	}
	return modules.Module{
		ID: "platforms",
		Operations: func(ops *httpapi.Operations) {
			httpapi.AddSettings(ops, a.Store, settings.Slack, a.Slack.Reconfigured)
			httpapi.AddSettings(ops, a.Store, settings.Telegram, a.Telegram.Reconfigured)
			httpapi.AddSettings(ops, a.Store, settings.Discord, a.Discord.Reconfigured)
			httpapi.Add(ops, huma.Operation{OperationID: "list-chat-connections", Method: http.MethodGet, Path: "/chat-connections", Summary: "How Slack, Telegram and Discord are doing",
				Tags: []string{"Channels"}, Extensions: spaces.ByHand()}, httpapi.Can(identity.SettingsRead),
				func(context.Context, *struct{}) (*httpapi.List[chat.ConnectionStatus], error) {
					list := []chat.ConnectionStatus{}
					for _, c := range links {
						list = append(list, c.Status())
					}
					return httpapi.ListOf(list, nil)
				})
		},
		Settings: []settings.Raw{settings.Slack, settings.Telegram, settings.Discord},
		Changed:  map[string]func(){settings.Slack.Name(): a.Slack.Reconfigured, settings.Telegram.Name(): a.Telegram.Reconfigured, settings.Discord.Name(): a.Discord.Reconfigured},
		Workers:  []func(context.Context){a.Slack.Run, a.Telegram.Run, a.Discord.Run},
		Jobs:     []scheduler.Job{{Name: "spaceman-health", Description: "Looks whether SpaceMan answers.", Every: time.Minute, Run: a.checkSpaceMan}},
		Checks:   checks,
		Events: []publish.EventType{
			{Name: "integration.failed", Description: "The connection to a chat platform broke."},
			{Name: "integration.recovered", Description: "The connection to a chat platform works again."},
			{Name: "spaceman.degraded", Description: "SpaceMan does not answer. Approved tasks wait."},
			{Name: "spaceman.recovered", Description: "SpaceMan answers again."},
		},
	}
}

// watch is what the server knows about SpaceMan's health.
type watch struct {
	mu     sync.Mutex
	reason string
}

func (w *watch) set(reason string) (changed bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	changed = (w.reason == "") != (reason == "")
	w.reason = reason
	return changed
}

func (w *watch) check(context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.reason != "" {
		return errors.New(w.reason)
	}
	return nil
}

// checkSpaceMan asks SpaceMan for something small, so that an administrator
// hears about an outage before an approval waits for it.
func (a *App) checkSpaceMan(ctx context.Context) error {
	c, err := a.Spaces.SpaceMan(ctx, spaces.ForReading)
	reason := ""
	if err == nil {
		if _, err = c.Spaces(ctx); err != nil {
			a.Spaces.LogFailed(ctx, "the health check", err)
			reason = spaces.Upstream(err).Error()
		}
	} else if !errors.Is(err, spaces.ErrNotConnected) {
		return err
	}
	if !a.spaceman.set(reason) {
		return nil
	}
	action := "recovered"
	if reason != "" {
		action = "degraded"
	}
	ctx = store.System(ctx, "spaceman")
	return a.Store.Tx(ctx, "spaceman.health", func(tx *sqlitedb.Tx) error {
		return a.Store.Record(ctx, tx, store.Change{Kind: "spaceman", Action: action, ID: "primary", Name: "SpaceMan", Details: map[string]any{"reason": reason}})
	})
}

// integration records that a connection broke or works again.
func (a *App) integration(ctx context.Context, platform string, ok bool, reason string) {
	action := "failed"
	if ok {
		action = "recovered"
	}
	ctx = store.System(ctx, platform)
	if err := a.Store.Tx(ctx, "integration", func(tx *sqlitedb.Tx) error {
		return a.Store.Record(ctx, tx, store.Change{Kind: "integration", Action: action, ID: platform, Name: platform, Details: map[string]any{"reason": reason}})
	}); err != nil && ctx.Err() == nil {
		a.log.Error("record the state of a connection", "platform", platform, "error", err)
	}
}
