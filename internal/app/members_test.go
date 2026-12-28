package app_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
)

func TestRoleChangeDoesNotAdd(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	var sp, u struct{ ID string }
	admin.Want(http.StatusCreated, "POST", "/api/v1/spaces", map[string]any{"upstream_id": "spc_01" + strings.Repeat("a", 24), "slug": "orbit", "name": "Orbit", "task_prefix": "ORB", "enabled": true,
		"participation": "members_only", "allow_proposals": true, "inquiry_access": "board_only", "notifications": map[string]bool{
			"created": false, "question": true, "approved": true, "rejected": true, "delivered": false, "completed": true}}, &sp)
	bob := newUser("bob", "viewer")
	bob["password"] = apptest.AdminPassword
	admin.Want(http.StatusCreated, "POST", "/api/v1/users", bob, &u)
	members := "/api/v1/spaces/" + sp.ID + "/members"
	path, change := members+"/"+u.ID, http.Header{"If-Match": {"*"}}
	role := func(want string) {
		t.Helper()
		var got list[struct{ Role string }]
		admin.Want(http.StatusOK, "GET", members, nil, &got)
		if want == "" && len(got.Items) != 0 || want != "" && (len(got.Items) != 1 || got.Items[0].Role != want) {
			t.Errorf("members %+v, want the role %q", got.Items, want)
		}
	}
	as := func(r string) map[string]string { return map[string]string{"role": r} }

	// Somebody who never was a member.
	admin.Want(http.StatusPreconditionFailed, "PUT", path, as("manager"), nil, change)
	role("")

	admin.Want(http.StatusNoContent, "PUT", path, as("viewer"), nil)
	admin.Want(http.StatusNoContent, "PUT", path, as("contributor"), nil, change)
	role("contributor")
	// Without the header the route still changes a role.
	admin.Want(http.StatusNoContent, "PUT", path, as("viewer"), nil)
	role("viewer")
	// Members have no entity tag that could match, so only "*" is accepted,
	// and an empty header neither changes nor adds.
	for header, status := range map[string]int{
		`"old"`: http.StatusPreconditionFailed, "viewer": http.StatusPreconditionFailed, `x, *`: http.StatusPreconditionFailed,
		"": http.StatusPreconditionRequired, "  ": http.StatusPreconditionRequired,
	} {
		admin.Want(status, "PUT", path, as("manager"), nil, http.Header{"If-Match": {header}})
	}
	role("viewer")

	// The header gives nobody a right.
	s.SignIn("bob", apptest.AdminPassword).Want(http.StatusForbidden, "PUT", path, as("manager"), nil, change)
	role("viewer")

	admin.Want(http.StatusNoContent, "DELETE", path, nil, nil)
	admin.Want(http.StatusPreconditionFailed, "PUT", path, as("manager"), nil, change)
	admin.Want(http.StatusPreconditionRequired, "PUT", path, as("manager"), nil, http.Header{"If-Match": {""}})
	role("")
	admin.Want(http.StatusNoContent, "PUT", path, as("contributor"), nil)
	role("contributor")
}
