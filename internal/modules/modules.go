// Package modules says what a feature of the server is made of. The app
// composes the enabled ones at start: there is no plug-in mechanism, only
// values of Module in one list (internal/app/modules.go).
package modules

import (
	"context"
	"net/http"

	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/health"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"

	"github.com/aurimasniekis/go-spacemate/internal/httpapi"
	"github.com/aurimasniekis/go-spacemate/internal/identity"
	"github.com/aurimasniekis/go-spacemate/internal/publish"
	"github.com/aurimasniekis/go-spacemate/internal/scheduler"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/storage"
)

// Route is a plain handler below the API's prefix.
type Route struct {
	Pattern string // such as "GET /things/{id}/stream"
	Rule    httpapi.Rule
	Handler http.Handler
}

// Module is one feature. Every field but ID may be left out. Nothing of a
// module that is off reaches the server: no route, job or permission.
type Module struct {
	// ID is its key in the features configuration and in GET /features.
	ID string
	// Permissions guard its operations. Roles and API tokens offer them.
	Permissions []identity.Permission
	// Operations declares its part of the HTTP API, which is also its tools
	// on the MCP server.
	Operations func(*httpapi.Operations)
	// Events are the changes, recorded with store.Record, that go out to
	// webhooks and Pulse.
	Events []publish.EventType
	// Kinds maps the kinds of resources it changes to the permission needed
	// to hear about changes on GET /changes.
	Kinds map[string]rbac.Permission
	// Visible narrows Kinds: whether the caller of ctx may hear about one
	// resource, for kinds whose resources belong to somebody. It is not asked
	// about a deletion: store.Change.Owner says who hears of that.
	Visible map[string]func(ctx context.Context, id string) bool
	// Routes are streams, which are not operations. The rule still guards
	// them.
	Routes []Route
	// Changed runs after one of its settings sections changed, however.
	Changed map[string]func()
	// Settings are its sections, for TerraLink. Operations declares them for
	// the API, with httpapi.AddSettings.
	Settings []settings.Raw
	// Jobs run at their interval; Workers run until their context ends.
	Jobs    []scheduler.Job
	Workers []func(context.Context)
	// Storage are the categories of the data it keeps.
	Storage []storage.Category
	// Checks are part of the health report.
	Checks []health.Check
	// TerraLink adds its resources to the Link.
	TerraLink func(*link.Link) error
}
