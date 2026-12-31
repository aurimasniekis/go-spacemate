package spaces

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/webapi"

	"github.com/aurimasniekis/go-spacemate/internal/identity"
)

// Level is how much about a space may be told to an audience.
type Level int

// Levels, each including those before it.
const (
	Disabled Level = iota
	BoardOnly
	ProjectSummary
	Documentation
	Technical
)

//nolint:gochecknoglobals // read-only
var levels = []string{"disabled", "board_only", "project_summary", "documentation", "technical_read_only"}

// ParseLevel reads a level. An unknown one discloses nothing.
func ParseLevel(s string) Level { return Level(max(0, slices.Index(levels, s))) }

func (l Level) String() string { return levels[l] }

func validLevel(s string) bool { return slices.Contains(levels, s) }

// Actor is who asks for something: an account, or a person on a chat platform
// with the account they linked, if any.
type Actor struct {
	UserID     string `json:"user_id,omitempty"`
	IdentityID string `json:"identity_id,omitempty"`
	Name       string `json:"name"`
	// TokenID is set for an API token, whose policy narrows its owner's access.
	TokenID string `json:"token_id,omitempty"`
	// can holds the permissions of the web session or token; nil: those of
	// the roles of UserID.
	can func(rbac.Permission) bool
}

// Stored is the actor as it is kept for later. The permissions of the moment
// stay behind: they are looked up again when they are needed.
func (a Actor) Stored() Actor { a.can = nil; return a }

// Caller returns the account that sent an HTTP request.
func Caller(ctx context.Context) (Actor, error) {
	p, ok := webapi.PrincipalFrom(ctx)
	if !ok {
		return Actor{}, apperr.New(apperr.CodeUnauthenticated, "sign in or send an API token")
	}
	name := p.DisplayName
	if name == "" {
		name = p.Username
	}
	return Actor{UserID: p.UserID, Name: name, TokenID: p.TokenID, can: p.Can}, nil
}

// Access is what an actor may do in one space.
type Access struct {
	Read    bool `json:"read"`
	Propose bool `json:"propose"`
	Review  bool `json:"review"`
	Manage  bool `json:"manage"`
	// Own is set when only the actor's own tasks are visible.
	Own   bool  `json:"-"`
	Level Level `json:"-"`
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Access decides what the actor may do in a space through the web, the API or
// a private conversation. Everything is looked up now, so a permission that
// was taken away is gone at once.
func (s *Service) Access(ctx context.Context, q querier, a Actor, sp Space) (Access, error) {
	var none Access
	if !sp.Enabled && a.UserID == "" {
		return none, nil
	}
	if a.UserID == "" {
		return Access{Own: a.IdentityID != ""}, nil // a stranger's direct message: their own tasks only
	}
	roles, member, err := standing(ctx, q, a.UserID, sp.ID)
	if err != nil || len(roles) == 0 {
		return none, err // no roles: the account is gone or disabled
	}
	can := a.can
	if can == nil {
		can = s.policy(roles)
	}
	admin := slices.Contains(roles, string(identity.RoleAdmin))
	out := Access{
		Manage:  admin && can(identity.SpacesManage),
		Review:  (admin || member == RoleManager) && can(identity.TasksReview) && a.TokenID == "" && sp.Enabled,
		Propose: (admin || member == RoleManager || member == RoleContributor) && can(identity.TasksPropose) && sp.AllowProposals && sp.Enabled,
		Read:    (admin || member != "" && sp.Enabled) && can(identity.TasksRead),
		Own:     a.IdentityID != "", // in a chat, one's own proposals stay reachable
	}
	if (admin || member != "") && sp.Enabled && can(identity.AssistantUse) {
		out.Level = ParseLevel(sp.InquiryAccess)
	}
	if a.TokenID == "" {
		return out, nil
	}
	p, err := clientPolicy(ctx, q, a.TokenID)
	if err != nil || p == nil {
		return out, err
	}
	if len(p.SpaceIDs) > 0 && !slices.Contains(p.SpaceIDs, sp.ID) {
		return none, nil
	}
	out.Level = min(out.Level, ParseLevel(p.InquiryAccess))
	return out, nil
}

// ChannelAccess decides what the actor may do through a channel. The people
// in the channel read the answer, so the channel's level bounds what is told
// even to somebody who may see more elsewhere.
func (s *Service) ChannelAccess(ctx context.Context, q querier, a Actor, foreign bool, sp Space, b Binding) (Access, error) {
	var out Access
	if !sp.Enabled || !b.Enabled || b.SpaceID != sp.ID || foreign && !b.AllowForeign {
		return out, nil
	}
	own, err := s.Access(ctx, q, a, sp)
	if err != nil {
		return out, err
	}
	open := sp.Participation == ChannelParticipants && !b.closed()
	if !open && !own.Read {
		return out, nil
	}
	out.Level = min(ParseLevel(sp.InquiryAccess), ParseLevel(b.InquiryAccess))
	out.Read = out.Level >= BoardOnly
	out.Own = !out.Read
	out.Propose = b.AllowProposals && sp.AllowProposals && (open || own.Propose)
	return out, nil // never Review or Manage: approving needs the web application
}

// Member reports whether an active account is a member of a space now. An
// administrator who is not listed there is none, whatever else they may do.
func (s *Service) Member(ctx context.Context, q querier, userID, spaceID string) (bool, error) {
	roles, member, err := standing(ctx, q, userID, spaceID)
	return len(roles) > 0 && member != "", err
}

// MemberOrManager reports whether an active account may ask a space, and let
// others ask it: its members, and whoever manages spaces and so could make
// themselves one at any time.
func (s *Service) MemberOrManager(ctx context.Context, q querier, userID, spaceID string) (bool, error) {
	roles, member, err := standing(ctx, q, userID, spaceID)
	if err != nil || len(roles) == 0 {
		return false, err
	}
	return member != "" || s.policy(roles)(identity.SpacesManage), nil
}

func standing(ctx context.Context, q querier, userID, spaceID string) (roles []string, member string, err error) {
	var raw string
	err = q.QueryRowContext(ctx, `SELECT (SELECT json_group_array(role) FROM user_roles WHERE user_id = u.id),
		coalesce((SELECT role FROM space_members WHERE user_id = u.id AND space_id = ?), '') FROM users u WHERE u.id = ? AND u.disabled = 0`, spaceID, userID).Scan(&raw, &member)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return roles, member, errors.Join(json.Unmarshal([]byte(raw), &roles))
}

// policy returns the permissions of roles.
func (s *Service) policy(roles []string) func(rbac.Permission) bool {
	var held []rbac.Permission
	for _, r := range roles {
		held = append(held, s.roles().Roles[rbac.Role(r)]...)
	}
	return func(want rbac.Permission) bool { return rbac.Covers(held, []rbac.Permission{want}) }
}

// ErrNoSpace is what somebody hears about a space they may not see.
//
//nolint:gochecknoglobals // sentinel
var ErrNoSpace = apperr.New(apperr.CodeNotFound, "no such space")

// Open returns a space, by ID or slug, and what the caller of an HTTP request
// may do in it.
func (s *Service) Open(ctx context.Context, ref string) (Actor, Space, Access, error) {
	a, err := Caller(ctx)
	if err != nil {
		return a, Space{}, Access{}, err
	}
	sp, err := s.get(ctx, s.st.Read(), ref)
	if err != nil {
		return a, sp, Access{}, err
	}
	acc, err := s.Access(ctx, s.st.Read(), a, sp)
	if err == nil && !acc.Read && !acc.Manage {
		return a, Space{}, Access{}, ErrNoSpace
	}
	return a, sp, acc, err
}

// Scope is somebody working in one space. What they may do is looked up in
// the transaction that needs it, so a decision never rests on an old answer.
type Scope struct {
	Actor   Actor
	SpaceID string
	look    func(ctx context.Context, q querier) (Space, Access, error)
}

// Look returns the space and what the actor may do in it now.
func (s Scope) Look(ctx context.Context, q querier) (Space, Access, error) {
	if s.look == nil {
		return Space{}, Access{}, ErrNoSpace
	}
	return s.look(ctx, q)
}

// Direct is an actor working through the web, the API or a private
// conversation.
func (s *Service) Direct(a Actor, spaceID string) Scope {
	return Scope{Actor: a, SpaceID: spaceID, look: func(ctx context.Context, q querier) (Space, Access, error) {
		sp, err := s.get(ctx, q, spaceID)
		if err != nil {
			return sp, Access{}, err
		}
		acc, err := s.Access(ctx, q, a, sp)
		return sp, acc, err
	}}
}

// Through is an actor working through a channel.
func (s *Service) Through(a Actor, foreign bool, spaceID, bindingID string) Scope {
	return Scope{Actor: a, SpaceID: spaceID, look: func(ctx context.Context, q querier) (Space, Access, error) {
		sp, err := s.get(ctx, q, spaceID)
		if err != nil {
			return sp, Access{}, err
		}
		b, err := s.Binding(ctx, q, bindingID)
		if err != nil {
			return sp, Access{}, err
		}
		acc, err := s.ChannelAccess(ctx, q, a, foreign, sp, b)
		return sp, acc, err
	}}
}

// ForAssistant is the scope without what only a person may do. A model works
// with it, so no words in a chat can make it decide about a task.
func (s Scope) ForAssistant() Scope {
	look := s.look
	s.look = func(ctx context.Context, q querier) (Space, Access, error) {
		sp, acc, err := look(ctx, q)
		acc.Review, acc.Manage = false, false
		return sp, acc, err
	}
	return s
}
