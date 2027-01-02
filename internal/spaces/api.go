package spaces

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/mcpserver"

	"github.com/aurimasniekis/go-spacemate/internal/httpapi"
	"github.com/aurimasniekis/go-spacemate/internal/identity"
	"github.com/aurimasniekis/go-spacemate/internal/modules"
	"github.com/aurimasniekis/go-spacemate/internal/publish"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
)

type setMemberInput struct {
	httpapi.ByID
	UserID  string `path:"user_id"`
	IfMatch string `header:"If-Match" doc:"Send * when changing a role: refused with 412 if they are not a member. Leave out to add."`
	Body    struct {
		Role string `json:"role" enum:"viewer,contributor,manager"`
	}
	sent bool // If-Match, which may be empty
}

// Resolve notes whether If-Match was sent: huma reads an empty header as none.
func (in *setMemberInput) Resolve(ctx huma.Context) []error {
	ctx.EachHeader(func(name, _ string) {
		in.sent = in.sent || strings.EqualFold(name, "If-Match")
	})
	return nil
}

func (in *setMemberInput) precondition() *string {
	if !in.sent {
		return nil
	}
	return &in.IfMatch
}

// ByHand marks an operation that only people use, never an MCP client.
func ByHand() map[string]any { return map[string]any{mcpserver.ExtClass: "excluded"} }

// Discovered is a space of SpaceMan and whether it is connected here.
type Discovered struct {
	spaceman.Space
	ConnectedAs string `json:"connected_as" doc:"ID of the space here; empty: not connected"`
}

// ConnectionStatus says whether each token works.
type ConnectionStatus struct {
	Configured bool   `json:"configured"`
	ReadError  string `json:"read_error" doc:"Empty: discovery and knowledge work"`
	InboxError string `json:"inbox_error" doc:"Empty: SpaceMan accepts the token for approved tasks"`
	FilesNote  string `json:"files_note" doc:"Why this SpaceMan hands over no files for requesters; empty: nothing known"`
}

// handsOver is the first version of SpaceMan in which agents hand files over.
var handsOver = [3]int{0, 1, 35} //nolint:gochecknoglobals // read-only

// HandsOver reports whether version is certainly one in which agents hand files
// over.
func HandsOver(version string) bool {
	_, ok := parse(version)
	return ok && !older(version, handsOver)
}

func parse(version string) (got [3]int, ok bool) {
	core, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), "-")
	n, err := fmt.Sscanf(core, "%d.%d.%d", &got[0], &got[1], &got[2])
	return got, n == 3 && err == nil
}

// older reports whether version is certainly before want.
func older(version string, want [3]int) bool {
	got, ok := parse(version)
	return ok && slices.Compare(got[:], want[:]) < 0
}

// Discover lists SpaceMan's spaces.
func (s *Service) Discover(ctx context.Context) ([]Discovered, error) {
	c, err := s.SpaceMan(ctx, ForReading)
	if err != nil {
		return nil, err
	}
	up, err := c.Spaces(ctx)
	if err != nil {
		s.LogFailed(ctx, "list the spaces", err)
		return nil, Upstream(err)
	}
	here, err := s.All(ctx)
	if err != nil {
		return nil, err
	}
	out := []Discovered{}
	for _, u := range up {
		d := Discovered{Space: u}
		if i := slices.IndexFunc(here, func(h Space) bool { return h.UpstreamID == u.ID }); i >= 0 {
			d.ConnectedAs = here[i].ID
		}
		out = append(out, d)
	}
	return out, nil
}

// Status tries both tokens. Neither try changes anything.
func (s *Service) Status(ctx context.Context) (ConnectionStatus, error) {
	v, err := settings.SpaceMan.Get(ctx, s.st.Read())
	if err != nil {
		return ConnectionStatus{}, err
	}
	out := ConnectionStatus{Configured: v.URL != "" && v.HasReadToken && v.HasInboxToken}
	say := func(err error) string {
		if err = Upstream(err); err != nil {
			return err.Error()
		}
		return ""
	}
	if c, err := s.SpaceMan(ctx, ForReading); err != nil {
		out.ReadError = say(err)
	} else {
		_, err := c.Spaces(ctx)
		s.LogFailed(ctx, "the check of the token for reading", err)
		out.ReadError = say(err)
	}
	c, err := s.SpaceMan(ctx, ForInbox)
	if err != nil {
		out.InboxError = say(err)
		return out, nil
	}
	if v, err := c.Version(ctx); err == nil && older(v, handsOver) {
		out.FilesNote = "This SpaceMan is version " + strings.TrimPrefix(v, "v") + ". Agents can hand files to requesters from 0.1.35 on; everything else works."
	}
	here, err := s.All(ctx)
	if err != nil {
		return out, err
	}
	for _, sp := range here {
		if sp.Enabled {
			_, err := c.FindInboxItem(ctx, sp.UpstreamID, "spacemate:status", time.Now())
			s.LogFailed(ctx, "the check of the token for the inbox", err)
			out.InboxError = say(err)
			return out, nil
		}
	}
	return out, nil
}

// KnowledgeFile is a file of a role's memory that could be told.
type KnowledgeFile struct {
	Role string `json:"role"`
	Path string `json:"path"`
}

func (s *Service) knowledgeFiles(ctx context.Context, id string) ([]KnowledgeFile, error) {
	sp, err := s.get(ctx, s.st.Read(), id)
	if err != nil {
		return nil, err
	}
	c, err := s.SpaceMan(ctx, ForReading)
	if err != nil {
		return nil, err
	}
	roles, err := c.MemoryRoles(ctx, sp.UpstreamID)
	if err != nil {
		return nil, Upstream(err)
	}
	out := []KnowledgeFile{}
	for _, r := range roles {
		files, err := c.MemoryFiles(ctx, sp.UpstreamID, r)
		if err != nil {
			return nil, Upstream(err)
		}
		for _, f := range files {
			out = append(out, KnowledgeFile{r, f})
		}
	}
	return out, nil
}

// Module returns the feature.
func (s *Service) Module() modules.Module {
	return modules.Module{
		ID: "spaces",
		Permissions: []identity.Permission{
			{Permission: identity.SpacesRead, Label: "See the spaces one is a member of", From: identity.RoleViewer},
			{Permission: identity.SpacesManage, Label: "Manage spaces, members and channels", From: identity.RoleAdmin},
		},
		Operations: s.operations,
		Settings:   []settings.Raw{settings.SpaceMan},
		Kinds:      map[string]rbac.Permission{"space": identity.SpacesRead, "channel": identity.SpacesManage},
		Events: []publish.EventType{
			{Name: "space.created", Description: "A space was connected."},
			{Name: "space.updated", Description: "A space's settings changed."},
			{Name: "space.deleted", Description: "A space was removed."},
		},
		TerraLink: s.terralink,
	}
}

//nolint:funlen // one declaration after the other
func (s *Service) operations(ops *httpapi.Operations) {
	httpapi.AddSettings(ops, s.st, settings.SpaceMan, nil)
	read, manage := httpapi.Can(identity.SpacesRead), httpapi.Can(identity.SpacesManage)
	tags, channels, people := []string{"Spaces"}, []string{"Channels"}, []string{"Chat accounts"}
	httpapi.Add(ops, huma.Operation{OperationID: "list-spaces", Method: http.MethodGet, Path: "/spaces", Summary: "List spaces", Description: "The spaces you take part in, and what you may do in each.", Tags: tags}, read,
		func(ctx context.Context, _ *struct{}) (*httpapi.List[Visible], error) {
			a, err := Caller(ctx)
			if err != nil {
				return nil, err
			}
			return httpapi.ListOf(s.For(ctx, a))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-space", Method: http.MethodGet, Path: "/spaces/{id}", Summary: "Get a space", Description: "By ID or slug.", Tags: tags}, read,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.Versioned[Visible], error) {
			_, sp, acc, err := s.Open(ctx, in.ID)
			return httpapi.VersionedOf(Visible{Public(sp, acc), acc}, err)
		})
	httpapi.Add(ops, huma.Operation{OperationID: "create-space", Method: http.MethodPost, Path: "/spaces", Summary: "Connect a space", Tags: tags, DefaultStatus: http.StatusCreated}, manage,
		func(ctx context.Context, in *struct{ Body Input }) (*httpapi.Versioned[Space], error) {
			return httpapi.VersionedOf(s.Create(ctx, in.Body))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "update-space", Method: http.MethodPut, Path: "/spaces/{id}", Summary: "Change a space", Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			humakit.IfMatchInput
			Body Input
		}) (*httpapi.Versioned[Space], error) {
			return httpapi.VersionedOf(s.Update(ctx, in.ID, in.Body, httpapi.Matches[Space](in.IfMatchInput)))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "delete-space", Method: http.MethodDelete, Path: "/spaces/{id}", Summary: "Remove a space",
		Description: "Only one without tasks; disable any other. Nothing changes in SpaceMan.", Tags: tags}, manage,
		func(ctx context.Context, in *httpapi.ByID) (*struct{}, error) { return nil, s.Delete(ctx, in.ID) })
	httpapi.Add(ops, huma.Operation{OperationID: "list-space-members", Method: http.MethodGet, Path: "/spaces/{id}/members", Summary: "List the members of a space", Tags: tags}, manage,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.List[Member], error) {
			return httpapi.ListOf(s.Members(ctx, in.ID))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "set-space-member", Method: http.MethodPut, Path: "/spaces/{id}/members/{user_id}", Summary: "Add a member or change their role",
		Description: "Somebody who is not a member is added. Send If-Match: * when changing a role: refused with 412 if they are not a member. Leave it out to add.", Tags: tags}, manage,
		func(ctx context.Context, in *setMemberInput) (*struct{}, error) {
			return nil, s.setMember(ctx, in.ID, in.UserID, in.Body.Role, in.precondition())
		})
	httpapi.Add(ops, huma.Operation{OperationID: "remove-space-member", Method: http.MethodDelete, Path: "/spaces/{id}/members/{user_id}", Summary: "Remove a member", Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			UserID string `path:"user_id"`
		}) (*struct{}, error) {
			return nil, s.SetMember(ctx, in.ID, in.UserID, "")
		})
	httpapi.Add(ops, huma.Operation{OperationID: "list-knowledge-files", Method: http.MethodGet, Path: "/spaces/{id}/knowledge-files", Summary: "List what the assistant could be allowed to read", Tags: tags, Extensions: ByHand()}, manage,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.List[KnowledgeFile], error) {
			return httpapi.ListOf(s.knowledgeFiles(ctx, in.ID))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "discover-spaces", Method: http.MethodGet, Path: "/spaceman/spaces", Summary: "List the spaces of SpaceMan", Tags: tags}, manage,
		func(ctx context.Context, _ *struct{}) (*httpapi.List[Discovered], error) {
			return httpapi.ListOf(s.Discover(ctx))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-spaceman-status", Method: http.MethodGet, Path: "/spaceman/status", Summary: "Check the connection to SpaceMan", Tags: tags}, manage,
		func(ctx context.Context, _ *struct{}) (*httpapi.Body[ConnectionStatus], error) {
			return httpapi.BodyOf(s.Status(ctx))
		})

	httpapi.Add(ops, huma.Operation{OperationID: "list-channels", Method: http.MethodGet, Path: "/channels", Summary: "List channels", Description: "Slack and Discord channels, and Telegram groups and topics; those without a space first.", Tags: channels}, manage,
		func(ctx context.Context, in *struct {
			Space string `query:"space" doc:"Only those of this space"`
		}) (*httpapi.List[Binding], error) {
			return httpapi.ListOf(s.Bindings(ctx, in.Space))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-channel", Method: http.MethodGet, Path: "/channels/{id}", Summary: "Get a channel", Tags: channels}, manage,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.Versioned[Binding], error) {
			return httpapi.VersionedOf(s.Binding(ctx, s.st.Read(), in.ID))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "create-channel", Method: http.MethodPost, Path: "/channels", Summary: "Add a channel", Tags: channels, DefaultStatus: http.StatusCreated}, manage,
		func(ctx context.Context, in *struct{ Body BindingInput }) (*httpapi.Versioned[Binding], error) {
			return httpapi.VersionedOf(s.SaveBinding(ctx, "", in.Body, nil))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "update-channel", Method: http.MethodPut, Path: "/channels/{id}", Summary: "Change a channel", Tags: channels}, manage,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			humakit.IfMatchInput
			Body BindingInput
		}) (*httpapi.Versioned[Binding], error) {
			return httpapi.VersionedOf(s.SaveBinding(ctx, in.ID, in.Body, httpapi.Matches[Binding](in.IfMatchInput)))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "delete-channel", Method: http.MethodDelete, Path: "/channels/{id}", Summary: "Forget a channel", Tags: channels}, manage,
		func(ctx context.Context, in *httpapi.ByID) (*struct{}, error) {
			return nil, s.DeleteBinding(ctx, in.ID)
		})

	httpapi.Add(ops, huma.Operation{OperationID: "list-chat-accounts", Method: http.MethodGet, Path: "/chat-accounts", Summary: "List the people of the chat platforms", Tags: people}, manage,
		func(ctx context.Context, _ *struct{}) (*httpapi.List[Identity], error) {
			return httpapi.ListOf(s.Identities(ctx, ""))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "unlink-chat-account", Method: http.MethodDelete, Path: "/chat-accounts/{id}/link", Summary: "Separate a chat account from its user", Tags: people}, manage,
		func(ctx context.Context, in *httpapi.ByID) (*struct{}, error) { return nil, s.Unlink(ctx, in.ID, "") })
	mine := func(ctx context.Context) (Actor, error) {
		a, err := Caller(ctx)
		if err == nil && a.TokenID != "" {
			err = apperr.New(apperr.CodeForbidden, "sign in to the web application for this")
		}
		return a, err
	}
	httpapi.Add(ops, huma.Operation{OperationID: "list-my-chat-accounts", Method: http.MethodGet, Path: "/me/chat-accounts", Summary: "List my linked chat accounts", Tags: people, Extensions: ByHand()}, httpapi.SignedIn(),
		func(ctx context.Context, _ *struct{}) (*httpapi.List[Identity], error) {
			a, err := mine(ctx)
			if err != nil {
				return nil, err
			}
			return httpapi.ListOf(s.Identities(ctx, a.UserID))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "create-link-code", Method: http.MethodPost, Path: "/me/chat-accounts/codes", Summary: "Make a code that links a chat account to me",
		Description: "Send it to the bot in a direct message. It works once, for ten minutes.", Tags: people, Extensions: ByHand()}, httpapi.SignedIn(),
		func(ctx context.Context, _ *struct{}) (*httpapi.Body[LinkCodeAnswer], error) {
			a, err := mine(ctx)
			if err != nil {
				return nil, err
			}
			code, until, err := s.LinkCode(ctx, a.UserID)
			return httpapi.BodyOf(LinkCodeAnswer{code, until}, err)
		})
	httpapi.Add(ops, huma.Operation{OperationID: "unlink-my-chat-account", Method: http.MethodDelete, Path: "/me/chat-accounts/{id}", Summary: "Separate a chat account from me", Tags: people, Extensions: ByHand()}, httpapi.SignedIn(),
		func(ctx context.Context, in *httpapi.ByID) (*struct{}, error) {
			a, err := mine(ctx)
			if err != nil {
				return nil, err
			}
			return nil, s.Unlink(ctx, in.ID, a.UserID)
		})

	clients := []string{"Clients"}
	owned := func(ctx context.Context, tokenID string) (Actor, error) {
		a, err := mine(ctx)
		if err != nil {
			return a, err
		}
		ok, err := s.ownsToken(ctx, a.UserID, tokenID)
		if err == nil && !ok {
			err = apperr.New(apperr.CodeNotFound, "no such token")
		}
		return a, err
	}
	httpapi.Add(ops, huma.Operation{OperationID: "get-client-policy", Method: http.MethodGet, Path: "/clients/{id}/policy", Summary: "What one of my API tokens may do here", Tags: clients, Extensions: ByHand()}, httpapi.SignedIn(),
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.Body[ClientPolicy], error) {
			if _, err := owned(ctx, in.ID); err != nil {
				return nil, err
			}
			p, err := s.ClientPolicyOf(ctx, in.ID)
			if p == nil {
				p = &ClientPolicy{TokenID: in.ID, SpaceIDs: []string{}, InquiryAccess: Technical.String()}
			}
			return httpapi.BodyOf(*p, err)
		})
	httpapi.Add(ops, huma.Operation{OperationID: "set-client-policy", Method: http.MethodPut, Path: "/clients/{id}/policy", Summary: "Narrow what one of my API tokens may do here", Tags: clients, Extensions: ByHand()}, httpapi.SignedIn(),
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body ClientPolicy
		}) (*struct{}, error) {
			a, err := owned(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			return nil, s.SetClientPolicy(ctx, a.UserID, in.ID, in.Body)
		})
}

// LinkCodeAnswer is a code to send to the bot.
type LinkCodeAnswer struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) ownsToken(ctx context.Context, userID, tokenID string) (bool, error) {
	list, err := s.tokens(ctx, userID)
	return slices.Contains(list, tokenID), err
}
