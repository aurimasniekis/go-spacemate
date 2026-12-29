package spaces

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/identity"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Member is an account that takes part in a space.
type Member struct {
	UserID string `json:"user_id"`
	Name   string `json:"name" readOnly:"true" required:"false"`
	Role   string `json:"role" enum:"viewer,contributor,manager" doc:"viewer reads and asks, contributor also proposes, manager also reviews (with the role Reviewer)"`
}

// Members lists the members of a space.
func (s *Service) Members(ctx context.Context, spaceID string) ([]Member, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT m.user_id, coalesce(nullif(u.display_name, ''), u.username), m.role FROM space_members m JOIN users u ON u.id = m.user_id
		WHERE m.space_id = ? ORDER BY 2 COLLATE NOCASE, 1`, spaceID)
	return store.Collect(rows, err, func(r *sql.Rows) (m Member, err error) {
		err = r.Scan(&m.UserID, &m.Name, &m.Role)
		return m, err
	})
}

// SetMember adds a member or changes their role; an empty role removes them.
func (s *Service) SetMember(ctx context.Context, spaceID, userID, role string) error {
	return s.setMember(ctx, spaceID, userID, role, nil)
}

// setMember is SetMember with the If-Match header of a request, nil when it
// was not sent. With "*" it only changes the role of a member, so that a list
// that is out of date does not add somebody who was removed.
func (s *Service) setMember(ctx context.Context, spaceID, userID, role string, ifMatch *string) error {
	if role != "" && !slices.Contains([]string{RoleViewer, RoleContributor, RoleManager}, role) {
		return apperr.New(apperr.CodeInvalid, "%q is not a role", role)
	}
	return s.st.Tx(ctx, "space.member", func(tx *sqlitedb.Tx) error {
		sp, err := s.get(ctx, tx, spaceID)
		if err != nil {
			return err
		}
		if ifMatch != nil {
			// Members have no entity tag, so only "*" can hold. An empty
			// header is a mistake, not a wish to add.
			switch strings.TrimSpace(*ifMatch) {
			case "":
				return apperr.New(apperr.CodePreconditionRequired, "If-Match is empty. Send * to change a role, or leave it out to add.")
			case "*":
			default:
				return apperr.New(apperr.CodePrecondition, "Members have no entity tag. Send If-Match: * to change a role.")
			}
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM space_members WHERE space_id = ? AND user_id = ?`, sp.ID, userID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return apperr.New(apperr.CodePrecondition, "This person is not a member of the space. Add them to give them a role.")
			}
		}
		if role == "" {
			if ok, err := store.Changed(ctx, tx, `DELETE FROM space_members WHERE space_id = ? AND user_id = ?`, sp.ID, userID); err != nil || !ok {
				if err == nil {
					err = apperr.New(apperr.CodeNotFound, "not a member")
				}
				return err
			}
		} else {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE id = ?`, userID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return apperr.New(apperr.CodeNotFound, "no such user")
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO space_members (space_id, user_id, role, created_at) VALUES (?, ?, ?, ?)
				ON CONFLICT (space_id, user_id) DO UPDATE SET role = excluded.role`, sp.ID, userID, role, tx.NowMillis()); err != nil {
				return err
			}
		}
		return s.st.Record(ctx, tx, store.Change{Kind: "space", Action: "members", ID: sp.ID, Name: sp.Name, Details: map[string]any{"user_id": userID, "role": role}})
	})
}

// ClientPolicy narrows what one API token may do.
type ClientPolicy struct {
	TokenID         string   `json:"token_id" readOnly:"true" required:"false"`
	SpaceIDs        []string `json:"space_ids" doc:"Spaces the token may use; none: all its owner may"`
	InquiryAccess   string   `json:"inquiry_access" enum:"disabled,board_only,project_summary,documentation,technical_read_only"`
	RequestsPerHour int      `json:"requests_per_hour" minimum:"0" maximum:"100000" doc:"Questions to the assistant and proposals; 0: no limit"`
}

func clientPolicy(ctx context.Context, q querier, tokenID string) (*ClientPolicy, error) {
	p := ClientPolicy{TokenID: tokenID}
	var ids string
	err := q.QueryRowContext(ctx, `SELECT space_ids, inquiry_access, requests_per_hour FROM client_policies WHERE token_id = ?`, tokenID).Scan(&ids, &p.InquiryAccess, &p.RequestsPerHour)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // no policy is a valid answer
	}
	if err != nil {
		return nil, err
	}
	return &p, json.Unmarshal([]byte(ids), &p.SpaceIDs)
}

// Reaches says whether a token may see what belongs to a space, and, with no
// space, what belongs to none. A token that is narrowed to spaces does not.
func (s *Service) Reaches(ctx context.Context, tokenID, spaceID string) (bool, error) {
	p, err := clientPolicy(ctx, s.st.Read(), tokenID)
	if err != nil || p == nil || len(p.SpaceIDs) == 0 {
		return err == nil, err
	}
	return slices.Contains(p.SpaceIDs, spaceID), nil
}

// ClientPolicyOf returns the policy of a token, or nil.
func (s *Service) ClientPolicyOf(ctx context.Context, tokenID string) (*ClientPolicy, error) {
	return clientPolicy(ctx, s.st.Read(), tokenID)
}

// SetClientPolicy narrows a token of userID.
func (s *Service) SetClientPolicy(ctx context.Context, userID, tokenID string, p ClientPolicy) error {
	if !validLevel(p.InquiryAccess) || p.RequestsPerHour < 0 {
		return apperr.New(apperr.CodeInvalid, "the policy has an unknown inquiry access or a negative limit")
	}
	if p.SpaceIDs == nil {
		p.SpaceIDs = []string{}
	}
	ids, err := json.Marshal(p.SpaceIDs)
	if err != nil {
		return err
	}
	return s.st.Tx(ctx, "client.policy", func(tx *sqlitedb.Tx) error {
		ok, err := store.Changed(ctx, tx, `INSERT INTO client_policies (token_id, user_id, space_ids, inquiry_access, requests_per_hour, updated_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (token_id) DO UPDATE SET space_ids = excluded.space_ids, inquiry_access = excluded.inquiry_access,
			requests_per_hour = excluded.requests_per_hour, updated_at = excluded.updated_at WHERE user_id = excluded.user_id`,
			tokenID, userID, string(ids), p.InquiryAccess, p.RequestsPerHour, tx.NowMillis())
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeNotFound, "no such token")
		}
		return s.st.Record(ctx, tx, store.Change{Kind: "client_policy", Action: "update", ID: tokenID, Name: tokenID,
			Details: map[string]any{"spaces": p.SpaceIDs, "inquiry_access": p.InquiryAccess, "requests_per_hour": p.RequestsPerHour}})
	})
}

// Person is somebody on a chat platform.
type Person struct {
	Platform     string `json:"platform"`
	Installation string `json:"installation"`
	ExternalID   string `json:"external_id"`
	Name         string `json:"display_name"`
	Bot          bool   `json:"is_bot"`
	// Foreign is somebody of another organization, as in Slack Connect.
	Foreign bool `json:"is_foreign"`
	// Email is an address the platform vouches for, and only set when it may
	// link the person to an account. It is not stored.
	Email string `json:"-"`
}

// Identity is a known person, and the account they proved to be theirs.
type Identity struct {
	ID string `json:"id"`
	Person
	UserID      string    `json:"user_id"`
	UserName    string    `json:"user_name"`
	ActiveSpace string    `json:"active_space"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Actor returns the identity as somebody who asks.
func (i Identity) Actor() Actor { return Actor{UserID: i.UserID, IdentityID: i.ID, Name: i.Name} }

const identityColumns = `i.id, i.platform, i.installation, i.external_id, i.display_name, i.is_bot, i.is_foreign, coalesce(i.user_id, ''),
	coalesce(nullif(u.display_name, ''), u.username, ''), coalesce(i.active_space, ''), i.updated_at FROM external_identities i LEFT JOIN users u ON u.id = i.user_id`

func scanIdentity(row func(...any) error) (i Identity, err error) {
	var at int64
	err = row(&i.ID, &i.Platform, &i.Installation, &i.ExternalID, &i.Name, &i.Bot, &i.Foreign, &i.UserID, &i.UserName, &i.ActiveSpace, &at)
	i.UpdatedAt = sqlitedb.FromMillis(at)
	return i, err
}

// Meet records a person and returns their identity. The platform's immutable
// ID decides who they are; the name is only for reading.
func (s *Service) Meet(ctx context.Context, tx *sqlitedb.Tx, p Person) (Identity, error) {
	id, err := ulid.NewPrefixed("idn")
	if err != nil {
		return Identity{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO external_identities (id, platform, installation, external_id, display_name, is_bot, is_foreign, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (platform, installation, external_id) DO UPDATE SET
		display_name = excluded.display_name, is_bot = excluded.is_bot, is_foreign = excluded.is_foreign, updated_at = excluded.updated_at`,
		id, p.Platform, p.Installation, p.ExternalID, p.Name, p.Bot, p.Foreign, tx.NowMillis(), tx.NowMillis()); err != nil {
		return Identity{}, err
	}
	i, err := scanIdentity(tx.QueryRowContext(ctx, `SELECT `+identityColumns+` WHERE i.platform = ? AND i.installation = ? AND i.external_id = ?`,
		p.Platform, p.Installation, p.ExternalID).Scan)
	if err != nil || p.Email == "" || p.Bot || p.Foreign || i.UserID != "" {
		return i, err
	}
	return s.match(ctx, tx, i, identity.NormalizeEmail(p.Email))
}

// match links an identity to the account with its address, unless somebody
// separated the two.
func (s *Service) match(ctx context.Context, tx *sqlitedb.Tx, i Identity, email string) (Identity, error) {
	var userID string
	err := tx.QueryRowContext(ctx, `SELECT u.id FROM users u JOIN external_identities i ON i.id = ? WHERE u.email = ? AND u.disabled = 0 AND i.separated = 0`, i.ID, email).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return i, nil
	}
	if err != nil {
		return i, err
	}
	if err := s.link(ctx, tx, i, userID, "email"); err != nil {
		return i, err
	}
	return s.Identity(ctx, tx, i.ID)
}

func (s *Service) link(ctx context.Context, tx *sqlitedb.Tx, i Identity, userID, by string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE external_identities SET user_id = ?, linked_at = ?, separated = 0 WHERE id = ?`, userID, tx.NowMillis(), i.ID); err != nil {
		return err
	}
	return s.st.Record(ctx, tx, store.Change{Kind: "identity", Action: "link", ID: i.ID, Name: i.Name, Details: map[string]any{"user_id": userID, "platform": i.Platform, "by": by}})
}

// Identity returns a known person.
func (s *Service) Identity(ctx context.Context, q querier, id string) (Identity, error) {
	return scanIdentity(q.QueryRowContext(ctx, `SELECT `+identityColumns+` WHERE i.id = ?`, id).Scan)
}

// Identities lists the people of the chat platforms; userID limits it to the
// ones linked to an account.
func (s *Service) Identities(ctx context.Context, userID string) ([]Identity, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT `+identityColumns+` WHERE i.is_bot = 0 AND (?1 = '' OR i.user_id = ?1) ORDER BY i.updated_at DESC LIMIT 500`, userID)
	return store.Collect(rows, err, func(r *sql.Rows) (Identity, error) { return scanIdentity(r.Scan) })
}

// SetActiveSpace remembers which space a person's direct messages are about.
func (s *Service) SetActiveSpace(ctx context.Context, tx *sqlitedb.Tx, identityID, spaceID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE external_identities SET active_space = ? WHERE id = ?`, spaceID, identityID)
	return err
}

const linkLifetime = 10 * time.Minute

func digest(code string) []byte {
	sum := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(code))))
	return sum[:]
}

// LinkCode returns a code that links the chat identity that sends it to the
// account. It works once, for ten minutes.
func (s *Service) LinkCode(ctx context.Context, userID string) (code string, expires time.Time, err error) {
	raw := make([]byte, 10)
	if _, err := rand.Read(raw); err != nil {
		return "", expires, err
	}
	code = base32.StdEncoding.EncodeToString(raw)
	err = s.st.Tx(ctx, "identity.code", func(tx *sqlitedb.Tx) error {
		expires = tx.Now().Add(linkLifetime)
		if _, err := tx.ExecContext(ctx, `DELETE FROM identity_link_codes WHERE user_id = ? OR expires_at < ?`, userID, tx.NowMillis()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO identity_link_codes (digest, user_id, expires_at) VALUES (?, ?, ?)`, digest(code), userID, expires.UnixMilli())
		return err
	})
	return code, expires, err
}

// ErrLinkCode is the answer to a wrong or old code.
//
//nolint:gochecknoglobals // sentinel
var ErrLinkCode = apperr.New(apperr.CodeInvalid, "the code is wrong or no longer valid; make a new one under Settings, Chat accounts")

// Link redeems a code for an identity. It is only called for direct messages:
// in a channel others would read the code.
func (s *Service) Link(ctx context.Context, tx *sqlitedb.Tx, i Identity, code string) error {
	var userID string
	err := tx.QueryRowContext(ctx, `DELETE FROM identity_link_codes WHERE digest = ? AND expires_at >= ? RETURNING user_id`, digest(code), tx.NowMillis()).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrLinkCode
	}
	if err != nil {
		return err
	}
	return s.link(ctx, tx, i, userID, "code")
}

// Unlink separates an identity from its account; userID limits it to the
// account's own. Only a code links it again.
func (s *Service) Unlink(ctx context.Context, id, userID string) error {
	return s.st.Tx(ctx, "identity.unlink", func(tx *sqlitedb.Tx) error {
		ok, err := store.Changed(ctx, tx, `UPDATE external_identities SET user_id = NULL, linked_at = NULL, separated = 1 WHERE id = ?1 AND user_id IS NOT NULL AND (?2 = '' OR user_id = ?2)`, id, userID)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeNotFound, "no such linked identity")
		}
		return s.st.Record(ctx, tx, store.Change{Kind: "identity", Action: "unlink", ID: id, Name: id})
	})
}

// BindingInput connects a channel to a space.
type BindingInput struct {
	Platform       string `json:"platform" enum:"slack,telegram,discord"`
	Installation   string `json:"installation" minLength:"1" maxLength:"64" doc:"Slack workspace ID (T…), Telegram bot ID or Discord application ID"`
	ChannelID      string `json:"channel_id" minLength:"1" maxLength:"64" doc:"Slack channel ID (C…), Telegram chat ID (-100…) or Discord channel ID"`
	TopicID        string `json:"topic_id" required:"false" maxLength:"32" doc:"Telegram forum topic; empty: the whole group"`
	Name           string `json:"name" required:"false" maxLength:"200"`
	SpaceID        string `json:"space_id" required:"false" doc:"Empty: known, but not connected"`
	Enabled        bool   `json:"enabled"`
	ReplyTriggers  bool   `json:"reply_triggers" doc:"Telegram and Discord: a reply to the bot also counts as addressing it. Slack never does this."`
	AllowProposals bool   `json:"allow_proposals"`
	AllowForeign   bool   `json:"allow_foreign" doc:"Slack Connect: answer people of other organizations too"`
	InquiryAccess  string `json:"inquiry_access" enum:"disabled,board_only,project_summary,documentation,technical_read_only" doc:"What everybody in the channel may read"`
	Notify         bool   `json:"notify" doc:"Tell the channel about its tasks"`
	// MembersOnly is nil when a caller does not say.
	MembersOnly *bool `json:"members_only,omitempty" required:"false" doc:"Only members of the space may ask here, also when the space is open to whoever is in a channel. Left out: as it is, and for a new channel true for Discord, where strangers can often join, and false otherwise"`
}

// closed says whether only members of the space take part in the channel.
func (in BindingInput) closed() bool { return in.MembersOnly == nil || *in.MembersOnly }

// closedAtFirst is the same for a channel nobody decided about yet.
func closedAtFirst(platform string) bool { return platform == "discord" }

// Binding is a channel, group or topic.
type Binding struct {
	ID string `json:"id"`
	BindingInput
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int64     `json:"version"`
	humakit.ETagField
}

// VersionOf is the source of the entity tag.
func (b Binding) VersionOf() any { return b.Version }

const bindingColumns = `id, platform, installation, channel_id, topic_id, name, coalesce(space_id, ''), enabled, reply_triggers, allow_proposals, allow_foreign,
	inquiry_access, notify, members_only, created_at, updated_at, version`

func scanBinding(row func(...any) error) (b Binding, err error) {
	var created, updated int64
	b.MembersOnly = new(bool)
	err = row(&b.ID, &b.Platform, &b.Installation, &b.ChannelID, &b.TopicID, &b.Name, &b.SpaceID, &b.Enabled, &b.ReplyTriggers, &b.AllowProposals, &b.AllowForeign,
		&b.InquiryAccess, &b.Notify, b.MembersOnly, &created, &updated, &b.Version)
	b.CreatedAt, b.UpdatedAt = sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated)
	b.SetETag(humakit.ETag(b.Version))
	return b, err
}

// Bindings lists the channels, those without a space first.
func (s *Service) Bindings(ctx context.Context, spaceID string) ([]Binding, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT `+bindingColumns+` FROM chat_bindings WHERE ?1 = '' OR space_id = ?1 ORDER BY space_id IS NOT NULL, platform, name COLLATE NOCASE, id`, spaceID)
	return store.Collect(rows, err, func(r *sql.Rows) (Binding, error) { return scanBinding(r.Scan) })
}

// Binding returns a channel by ID.
func (s *Service) Binding(ctx context.Context, q querier, id string) (Binding, error) {
	b, err := scanBinding(q.QueryRowContext(ctx, `SELECT `+bindingColumns+` FROM chat_bindings WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return b, apperr.New(apperr.CodeNotFound, "no such channel")
	}
	return b, err
}

// Resolve returns the binding of a channel: that of the topic when the topic
// has a space, and otherwise that of the whole channel. ok is false when no
// space is assigned.
func (s *Service) Resolve(ctx context.Context, q querier, platform, installation, channel, topic string) (b Binding, ok bool, err error) {
	b, err = scanBinding(q.QueryRowContext(ctx, `SELECT `+bindingColumns+` FROM chat_bindings WHERE platform = ? AND installation = ? AND channel_id = ?
		AND topic_id IN (?, '') AND space_id IS NOT NULL ORDER BY topic_id = '' LIMIT 1`, platform, installation, channel, topic).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return b, false, nil
	}
	return b, err == nil, err
}

// Discovered records a channel the bot was added to, so that an administrator
// can choose its space. It never assigns one: names prove nothing.
func (s *Service) Discovered(ctx context.Context, tx *sqlitedb.Tx, platform, installation, channel, topic, name string) error {
	id, err := ulid.NewPrefixed("chn")
	if err != nil {
		return err
	}
	ok, err := store.Changed(ctx, tx, `INSERT INTO chat_bindings (id, platform, installation, channel_id, topic_id, name, members_only, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'discovery', ?, ?) ON CONFLICT (platform, installation, channel_id, topic_id) DO UPDATE SET name = excluded.name
		WHERE name <> excluded.name AND excluded.name <> ''`, id, platform, installation, channel, topic, name, closedAtFirst(platform), tx.NowMillis(), tx.NowMillis())
	if err != nil || !ok {
		return err
	}
	return s.st.Notify(ctx, tx, store.Change{Kind: "channel", Action: "update", ID: id})
}

func (in *BindingInput) validate() error {
	var v apperr.Validation
	in.Name = strings.TrimSpace(in.Name)
	v.Check(slices.Contains([]string{"slack", "telegram", "discord"}, in.Platform), "platform", "must be slack, telegram or discord")
	v.Check(in.Installation != "", "installation", "must not be empty")
	v.Check(in.ChannelID != "", "channel_id", "must not be empty")
	v.Check(in.Platform != "slack" || !in.ReplyTriggers, "reply_triggers", "in Slack only a mention addresses the bot")
	v.Check(in.Platform == "telegram" || in.TopicID == "", "topic_id", "only Telegram has topics")
	v.Check(validLevel(in.InquiryAccess), "inquiry_access", "is unknown")
	return v.Err()
}

// SaveBinding creates a channel (empty id) or replaces one that check, which
// may be nil, accepts.
func (s *Service) SaveBinding(ctx context.Context, id string, in BindingInput, check func(Binding) error) (b Binding, err error) {
	if err := in.validate(); err != nil {
		return b, err
	}
	err = s.st.Tx(ctx, "channel.save", func(tx *sqlitedb.Tx) error {
		action, space := "update", sql.NullString{String: in.SpaceID, Valid: in.SpaceID != ""}
		closed := closedAtFirst(in.Platform)
		if space.Valid {
			if _, err := s.get(ctx, tx, in.SpaceID); err != nil {
				return err
			}
		}
		if id == "" {
			action = "create"
			if id, err = ulid.NewPrefixed("chn"); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO chat_bindings (id, platform, installation, channel_id, topic_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				id, in.Platform, in.Installation, in.ChannelID, in.TopicID, tx.NowMillis(), tx.NowMillis())
		} else {
			cur, gerr := s.Binding(ctx, tx, id)
			if gerr != nil {
				return gerr
			}
			if check != nil {
				if err := check(cur); err != nil {
					return err
				}
			}
			closed = cur.closed()
			_, err = tx.ExecContext(ctx, `UPDATE chat_bindings SET platform = ?, installation = ?, channel_id = ?, topic_id = ?, version = version + 1 WHERE id = ?`,
				in.Platform, in.Installation, in.ChannelID, in.TopicID, id)
		}
		if sqlitedb.IsConstraint(err) {
			return apperr.New(apperr.CodeAlreadyExists, "this channel is known already")
		}
		if err != nil {
			return err
		}
		if in.MembersOnly != nil {
			closed = *in.MembersOnly
		}
		if _, err := tx.ExecContext(ctx, `UPDATE chat_bindings SET name = ?, space_id = ?, enabled = ?, reply_triggers = ?, allow_proposals = ?, allow_foreign = ?,
			inquiry_access = ?, notify = ?, members_only = ?, updated_at = ? WHERE id = ?`, in.Name, space, in.Enabled, in.ReplyTriggers, in.AllowProposals, in.AllowForeign,
			in.InquiryAccess, in.Notify, closed, tx.NowMillis(), id); err != nil {
			return err
		}
		if b, err = s.Binding(ctx, tx, id); err != nil {
			return err
		}
		return s.st.Record(ctx, tx, store.Change{Kind: "channel", Action: action, ID: b.ID, Name: b.Name, Version: b.Version,
			Details: map[string]any{"platform": b.Platform, "channel_id": b.ChannelID, "topic_id": b.TopicID, "space_id": b.SpaceID, "inquiry_access": b.InquiryAccess, "enabled": b.Enabled, "members_only": b.closed()}})
	})
	return b, err
}

// DeleteBinding forgets a channel. Its conversations and tasks stay.
func (s *Service) DeleteBinding(ctx context.Context, id string) error {
	return s.st.Tx(ctx, "channel.delete", func(tx *sqlitedb.Tx) error {
		b, err := s.Binding(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_bindings WHERE id = ?`, id); err != nil {
			return err
		}
		return s.st.Record(ctx, tx, store.Change{Kind: "channel", Action: "delete", ID: b.ID, Name: b.Name})
	})
}
