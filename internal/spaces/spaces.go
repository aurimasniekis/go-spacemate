// Package spaces holds which SpaceMan spaces take part, who may do what in
// them, and which chat channels and chat identities belong to whom. Every
// decision about access is made here, never by a model.
package spaces

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Ways to take part in a space.
const (
	MembersOnly         = "members_only"
	ChannelParticipants = "channel_participants"
)

// Roles of members.
const (
	RoleViewer      = "viewer"
	RoleContributor = "contributor"
	RoleManager     = "manager"
)

// Primary is the only connection there is today.
const Primary = "primary"

// Source is knowledge of the SpaceMan space that may be told: files of the
// memory of one role. Nothing is told that no source names, because agents
// also keep notes about machines and access there.
type Source struct {
	Role    string `json:"role" maxLength:"48" doc:"Role whose memory holds the files"`
	Pattern string `json:"pattern" maxLength:"200" doc:"File name or pattern such as docs/*.md"`
	Level   string `json:"level" enum:"project_summary,documentation,technical_read_only" doc:"The least inquiry access that may read it"`
}

// Notify says which changes of a task people hear about: reviewers of new
// proposals, the requester of everything else.
type Notify struct {
	Created   bool `json:"created" doc:"Tell reviewers about new proposals"`
	Question  bool `json:"question" doc:"The reviewer asked for information"`
	Approved  bool `json:"approved"`
	Rejected  bool `json:"rejected"`
	Delivered bool `json:"delivered"`
	Completed bool `json:"completed"`
}

// Input creates or changes a space.
type Input struct {
	UpstreamID     string   `json:"upstream_id" pattern:"^spc_[0-9a-z]{26}$" doc:"ID of the SpaceMan space"`
	Slug           string   `json:"slug" pattern:"^[a-z0-9][a-z0-9-]{0,47}$"`
	Name           string   `json:"name" minLength:"1" maxLength:"100"`
	Description    string   `json:"description" required:"false" maxLength:"2000"`
	Icon           string   `json:"icon" required:"false" maxLength:"40" doc:"Name of an icon"`
	Color          string   `json:"color" required:"false" maxLength:"20" doc:"A color such as #3b82f6"`
	TaskPrefix     string   `json:"task_prefix" pattern:"^[A-Z][A-Z0-9]{1,9}$" doc:"Start of task keys, such as ORB. It cannot change after the first task."`
	Enabled        bool     `json:"enabled"`
	Participation  string   `json:"participation" enum:"members_only,channel_participants" doc:"channel_participants: whoever is in a connected channel takes part without an account"`
	AllowProposals bool     `json:"allow_proposals"`
	InquiryAccess  string   `json:"inquiry_access" enum:"disabled,board_only,project_summary,documentation,technical_read_only" doc:"The most the assistant may tell anybody about the project"`
	Instructions   string   `json:"instructions" required:"false" maxLength:"10000" doc:"Added to the assistant's instructions for this space"`
	Knowledge      []Source `json:"knowledge" required:"false" maxItems:"50"`
	Notifications  Notify   `json:"notifications"`
}

// Space is a SpaceMan space people work with here.
type Space struct {
	ID string `json:"id"`
	Input
	Connection string    `json:"connection"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	Version    int64     `json:"version"`
	humakit.ETagField
}

// VersionOf is the source of the entity tag.
func (s Space) VersionOf() any { return s.Version }

// Service manages spaces, members, channels and chat identities.
type Service struct {
	st    *store.Store
	roles func() rbac.Policy
	log   *slog.Logger
	usage usage
}

// New returns the service. roles says what each role may do.
func New(st *store.Store, roles func() rbac.Policy, log *slog.Logger) *Service {
	return &Service{st: st, roles: roles, log: log}
}

var (
	slugRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	prefixRE = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	colorRE  = regexp.MustCompile(`^(#[0-9a-fA-F]{6})?$`)
	upRE     = regexp.MustCompile(`^spc_[0-9a-z]{26}$`)
	roleRE   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
)

func (in *Input) validate() error {
	var v apperr.Validation
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	v.Check(upRE.MatchString(in.UpstreamID), "upstream_id", "must be the ID of a SpaceMan space")
	v.Check(slugRE.MatchString(in.Slug), "slug", "must be lower-case letters, digits and dashes")
	v.Check(in.Name != "" && len(in.Name) <= 400, "name", "must be 1 to 100 characters")
	v.Check(prefixRE.MatchString(in.TaskPrefix), "task_prefix", "must be 2 to 10 capital letters and digits")
	v.Check(colorRE.MatchString(in.Color), "color", "must be a color such as #3b82f6")
	v.Check(in.Participation == MembersOnly || in.Participation == ChannelParticipants, "participation", "is unknown")
	v.Check(validLevel(in.InquiryAccess), "inquiry_access", "is unknown")
	if in.Knowledge == nil {
		in.Knowledge = []Source{}
	}
	for _, k := range in.Knowledge {
		_, err := path.Match(k.Pattern, "")
		v.Check(roleRE.MatchString(k.Role), "knowledge", "%q is not a role", k.Role)
		v.Check(err == nil && k.Pattern != "", "knowledge", "%q is not a file name or pattern", k.Pattern)
		v.Check(ParseLevel(k.Level) >= ProjectSummary, "knowledge", "%q is not a level", k.Level)
	}
	return v.Err()
}

const columns = `id, connection, upstream_id, slug, name, description, icon, color, task_prefix, enabled, participation, allow_proposals,
	inquiry_access, instructions, knowledge, notifications, created_at, updated_at, version`

func scan(row func(...any) error) (Space, error) {
	var s Space
	var knowledge, notify string
	var created, updated int64
	if err := row(&s.ID, &s.Connection, &s.UpstreamID, &s.Slug, &s.Name, &s.Description, &s.Icon, &s.Color, &s.TaskPrefix, &s.Enabled, &s.Participation,
		&s.AllowProposals, &s.InquiryAccess, &s.Instructions, &knowledge, &notify, &created, &updated, &s.Version); err != nil {
		return s, err
	}
	s.CreatedAt, s.UpdatedAt = sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated)
	s.SetETag(humakit.ETag(s.VersionOf()))
	return s, errors.Join(json.Unmarshal([]byte(knowledge), &s.Knowledge), json.Unmarshal([]byte(notify), &s.Notifications))
}

func (s *Service) get(ctx context.Context, q querier, ref string) (Space, error) {
	sp, err := scan(q.QueryRowContext(ctx, `SELECT `+columns+` FROM spaces WHERE id = ?1 OR slug = ?1`, ref).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return sp, ErrNoSpace
	}
	return sp, err
}

// Get returns a space by ID or slug, without asking who wants to know.
func (s *Service) Get(ctx context.Context, q querier, ref string) (Space, error) {
	return s.get(ctx, q, ref)
}

// All lists every space, without asking who wants to know.
func (s *Service) All(ctx context.Context) ([]Space, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT `+columns+` FROM spaces ORDER BY name COLLATE NOCASE`)
	return store.Collect(rows, err, func(r *sql.Rows) (Space, error) { return scan(r.Scan) })
}

// Visible is a space and what the caller may do in it.
type Visible struct {
	Space
	Access Access `json:"access"`
}

// For lists the spaces an actor may see.
func (s *Service) For(ctx context.Context, a Actor) ([]Visible, error) {
	all, err := s.All(ctx)
	if err != nil {
		return nil, err
	}
	out := []Visible{}
	for _, sp := range all {
		acc, err := s.Access(ctx, s.st.Read(), a, sp)
		if err != nil {
			return nil, err
		}
		if acc.Read || acc.Manage {
			out = append(out, Visible{Public(sp, acc), acc})
		}
	}
	return out, nil
}

// Public returns a space without its configuration, unless acc manages it.
func Public(sp Space, acc Access) Space {
	if !acc.Manage {
		sp.Instructions, sp.Knowledge = "", []Source{}
	}
	return sp
}

func (s *Service) record(ctx context.Context, tx *sqlitedb.Tx, action string, sp Space) error {
	return s.st.Record(ctx, tx, store.Change{Kind: "space", Action: action, ID: sp.ID, Name: sp.Name, Version: sp.Version,
		Details: map[string]any{"slug": sp.Slug, "enabled": sp.Enabled, "participation": sp.Participation, "inquiry_access": sp.InquiryAccess, "knowledge": len(sp.Knowledge)}})
}

func taken(err error) error {
	if sqlitedb.IsConstraint(err) {
		return apperr.New(apperr.CodeAlreadyExists, "another space has this SpaceMan space, slug or task prefix")
	}
	return err
}

func marshal(in Input) (knowledge, notify string, err error) {
	k, err1 := json.Marshal(in.Knowledge)
	n, err2 := json.Marshal(in.Notifications)
	return string(k), string(n), errors.Join(err1, err2)
}

// Create adds a space.
func (s *Service) Create(ctx context.Context, in Input) (sp Space, err error) {
	if err := in.validate(); err != nil {
		return sp, err
	}
	id, err := ulid.NewPrefixed("spa")
	if err != nil {
		return sp, err
	}
	knowledge, notify, err := marshal(in)
	if err != nil {
		return sp, err
	}
	err = s.st.Tx(ctx, "space.create", func(tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO spaces (id, connection, upstream_id, slug, name, description, icon, color, task_prefix, enabled, participation,
			allow_proposals, inquiry_access, instructions, knowledge, notifications, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, Primary, in.UpstreamID, in.Slug, in.Name, in.Description, in.Icon, in.Color, in.TaskPrefix, in.Enabled, in.Participation,
			in.AllowProposals, in.InquiryAccess, in.Instructions, knowledge, notify, tx.NowMillis(), tx.NowMillis()); err != nil {
			return taken(err)
		}
		if sp, err = s.get(ctx, tx, id); err != nil {
			return err
		}
		return s.record(ctx, tx, "create", sp)
	})
	return sp, err
}

// Update replaces a space that check, which may be nil, accepts.
func (s *Service) Update(ctx context.Context, id string, in Input, check func(Space) error) (sp Space, err error) {
	if err := in.validate(); err != nil {
		return sp, err
	}
	knowledge, notify, err := marshal(in)
	if err != nil {
		return sp, err
	}
	err = s.st.Tx(ctx, "space.update", func(tx *sqlitedb.Tx) error {
		cur, err := s.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if check != nil {
			if err := check(cur); err != nil {
				return err
			}
		}
		var tasks int
		if err := tx.QueryRowContext(ctx, `SELECT last_number FROM spaces WHERE id = ?`, cur.ID).Scan(&tasks); err != nil {
			return err
		}
		var v apperr.Validation
		v.Check(tasks == 0 || cur.TaskPrefix == in.TaskPrefix, "task_prefix", "cannot change: tasks are named after it")
		v.Check(tasks == 0 || cur.UpstreamID == in.UpstreamID, "upstream_id", "cannot change: tasks were made for this SpaceMan space")
		if err := v.Err(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE spaces SET upstream_id = ?, slug = ?, name = ?, description = ?, icon = ?, color = ?, task_prefix = ?, enabled = ?,
			participation = ?, allow_proposals = ?, inquiry_access = ?, instructions = ?, knowledge = ?, notifications = ?, updated_at = ?, version = version + 1 WHERE id = ?`,
			in.UpstreamID, in.Slug, in.Name, in.Description, in.Icon, in.Color, in.TaskPrefix, in.Enabled, in.Participation, in.AllowProposals, in.InquiryAccess,
			in.Instructions, knowledge, notify, tx.NowMillis(), cur.ID); err != nil {
			return taken(err)
		}
		if sp, err = s.get(ctx, tx, cur.ID); err != nil {
			return err
		}
		return s.record(ctx, tx, "update", sp)
	})
	return sp, err
}

// Delete removes a space that has no tasks. One with tasks is history: it can
// only be disabled.
func (s *Service) Delete(ctx context.Context, id string) error {
	return s.st.Tx(ctx, "space.delete", func(tx *sqlitedb.Tx) error {
		sp, err := s.get(ctx, tx, id)
		if err != nil {
			return err
		}
		var tasks int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tasks WHERE space_id = ?`, sp.ID).Scan(&tasks); err != nil {
			return err
		}
		if tasks > 0 {
			return apperr.New(apperr.CodeConflict, "the space has %d tasks, which would be lost; disable it instead", tasks)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM spaces WHERE id = ?`, sp.ID); err != nil {
			return err
		}
		return s.record(ctx, tx, "delete", sp)
	})
}

// Purpose of a connection to SpaceMan, each with its own token.
type Purpose string

// The three tokens. What answers questions never holds the one that files work,
// and only what asks a project's space holds the one that asks.
const (
	ForReading Purpose = "read_token"
	ForInbox   Purpose = "inbox_token"
	ForAsking  Purpose = "inquiry_token"
)

// ErrNotConnected says that the connection to SpaceMan is not configured.
//
//nolint:gochecknoglobals // sentinel
var ErrNotConnected = apperr.New(apperr.CodeUnavailable, "SpaceMan is not connected; an administrator configures it under Settings, SpaceMan")

// SpaceMan returns a client of the connection.
func (s *Service) SpaceMan(ctx context.Context, p Purpose) (*spaceman.Client, error) {
	v, err := settings.SpaceMan.Get(ctx, s.st.Read())
	if err != nil {
		return nil, err
	}
	token, err := settings.SpaceMan.Secret(ctx, s.st, string(p))
	if err != nil {
		return nil, err
	}
	if v.URL == "" || token == "" {
		return nil, ErrNotConnected
	}
	return spaceman.New(v.URL, token), nil
}

// Upstream turns an error of SpaceMan into one people can act on.
func Upstream(err error) error {
	switch status := spaceman.Status(err); {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotConnected):
		return err
	case status == 401:
		return apperr.New(apperr.CodeUnavailable, "SpaceMan refused the token; it may be revoked or expired")
	case status == 403:
		return apperr.New(apperr.CodeUnavailable, "SpaceMan's token lacks a permission for this")
	case status == 404:
		return apperr.New(apperr.CodeNotFound, "SpaceMan does not know it, or the token may not see it")
	case status != 0:
		return apperr.New(apperr.CodeUnavailable, "%s", err.Error())
	}
	if why := spaceman.Why(err); why != "" {
		return apperr.New(apperr.CodeUnavailable, "SpaceMan could not be reached: %s", why)
	}
	return apperr.New(apperr.CodeUnavailable, "SpaceMan could not be reached")
}

// LogFailed writes down why a call to SpaceMan failed, which what people are
// told leaves out.
func (s *Service) LogFailed(ctx context.Context, what string, err error) {
	if err == nil || ctx.Err() != nil || errors.Is(err, ErrNotConnected) {
		return
	}
	s.log.WarnContext(ctx, "SpaceMan: "+what+" failed", "error", secret.Cause(err))
}

// SourcesFor returns the sources an audience may be told from.
func SourcesFor(sp Space, l Level) []Source {
	return slices.DeleteFunc(slices.Clone(sp.Knowledge), func(k Source) bool { return ParseLevel(k.Level) > l })
}
