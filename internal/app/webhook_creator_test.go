package app_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/publish"
)

// A webhook says who added it, also when that account is disabled or gone, and
// goes on either way.
func TestWebhookCreator(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	var ben struct{ ID string }
	user := map[string]any{"username": "ben", "display_name": "Ben Ode", "roles": []string{"admin"}, "password": "ben-has-a-password"}
	admin.Want(http.StatusCreated, "POST", "/api/v1/users", user, &ben)
	own := s.SignIn("ben", "ben-has-a-password")

	hook := func(name string) map[string]any {
		return map[string]any{"name": name, "url": "https://example.com/in?key=hidden", "enabled": true, "event_types": []string{}}
	}
	var h publish.Webhook
	own.Want(http.StatusCreated, "POST", "/api/v1/webhooks", hook("Ben's"), &h)
	if h.CreatedBy == nil || *h.CreatedBy != (publish.Creator{ID: ben.ID, Name: "Ben Ode"}) {
		t.Fatalf("created by %+v", h.CreatedBy)
	}
	var byToken publish.Webhook
	s.WithToken(own.Token("webhooks:manage", "webhooks:read")).Want(http.StatusCreated, "POST", "/api/v1/webhooks", hook("By a token"), &byToken)
	if byToken.CreatedBy == nil || byToken.CreatedBy.ID != ben.ID {
		t.Errorf("with a token, created by %+v", byToken.CreatedBy)
	}

	by := func() publish.Creator {
		t.Helper()
		var got publish.Webhook
		admin.Want(http.StatusOK, "GET", "/api/v1/webhooks/"+h.ID, nil, &got)
		if !got.Enabled || got.CreatedBy == nil {
			t.Fatalf("webhook %+v", got)
		}
		return *got.CreatedBy
	}
	// Somebody else changing it does not make it theirs.
	admin.Put(http.StatusOK, "/api/v1/webhooks/"+h.ID, hook("Ben's, renamed"), nil)
	user["display_name"], user["disabled"] = "Ben Odell", true
	delete(user, "password")
	admin.Put(http.StatusOK, "/api/v1/users/"+ben.ID, user, nil)
	if got := by(); got != (publish.Creator{ID: ben.ID, Name: "Ben Odell"}) {
		t.Errorf("disabled: %+v", got)
	}
	admin.Want(http.StatusNoContent, "DELETE", "/api/v1/users/"+ben.ID, nil, nil)
	if got := by(); got != (publish.Creator{ID: ben.ID, Name: "Ben Odell"}) {
		t.Errorf("deleted: %+v", got)
	}

	// Unknown is said as such, not left out.
	res := admin.Do(t.Context(), "GET", "/api/v1/webhooks", nil, nil)
	before, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if strings.Contains(string(before), `"created_by":null`) {
		t.Errorf("an unknown creator: %s", before)
	}
}
