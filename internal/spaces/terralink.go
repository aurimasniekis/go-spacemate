package spaces

import (
	"context"
	"database/sql"
	"strings"

	"github.com/aurimasniekis/go-x/apperr"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"

	"github.com/aurimasniekis/go-spacemate/internal/config"
	"github.com/aurimasniekis/go-spacemate/internal/identity"
	"github.com/aurimasniekis/go-spacemate/internal/store"
	"github.com/aurimasniekis/go-spacemate/internal/terralink"
)

func (s *Service) tokens(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT id FROM auth_api_tokens WHERE owner_id = ?`, userID)
	return store.Collect(rows, err, func(r *sql.Rows) (id string, err error) { err = r.Scan(&id); return id, err })
}

type spaceState struct {
	ID             string   `json:"id"`
	UpstreamID     string   `json:"spaceman_space_id"`
	Slug           string   `json:"slug"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Icon           string   `json:"icon"`
	Color          string   `json:"color"`
	TaskPrefix     string   `json:"task_prefix"`
	Enabled        bool     `json:"enabled"`
	Participation  string   `json:"participation"`
	AllowProposals bool     `json:"allow_proposals"`
	InquiryAccess  string   `json:"inquiry_access"`
	Instructions   string   `json:"instructions"`
	Knowledge      []Source `json:"knowledge"`
	NotifyOn       []string `json:"notify_on"`
}

func notifyList(n Notify) []string {
	out := []string{}
	for _, x := range []struct {
		on   bool
		name string
	}{{n.Approved, "approved"}, {n.Completed, "completed"}, {n.Created, "created"}, {n.Delivered, "delivered"}, {n.Question, "question"}, {n.Rejected, "rejected"}} {
		if x.on {
			out = append(out, x.name)
		}
	}
	return out
}

func notifySet(list []string) (n Notify) {
	for _, x := range list {
		switch x {
		case "approved":
			n.Approved = true
		case "completed":
			n.Completed = true
		case "created":
			n.Created = true
		case "delivered":
			n.Delivered = true
		case "question":
			n.Question = true
		case "rejected":
			n.Rejected = true
		}
	}
	return n
}

func spaceStateOf(sp Space, prior spaceState) spaceState {
	return spaceState{ID: sp.ID, UpstreamID: sp.UpstreamID, Slug: sp.Slug, Name: sp.Name, Description: sp.Description, Icon: sp.Icon, Color: sp.Color, TaskPrefix: sp.TaskPrefix,
		Enabled: sp.Enabled, Participation: sp.Participation, AllowProposals: sp.AllowProposals, InquiryAccess: sp.InquiryAccess, Instructions: sp.Instructions,
		Knowledge: terralink.OptionalList(sp.Knowledge, prior.Knowledge), NotifyOn: terralink.OptionalList(notifyList(sp.Notifications), prior.NotifyOn)}
}

func (c spaceState) input() Input {
	return Input{UpstreamID: c.UpstreamID, Slug: c.Slug, Name: c.Name, Description: c.Description, Icon: c.Icon, Color: c.Color, TaskPrefix: c.TaskPrefix, Enabled: c.Enabled,
		Participation: c.Participation, AllowProposals: c.AllowProposals, InquiryAccess: c.InquiryAccess, Instructions: c.Instructions, Knowledge: c.Knowledge, Notifications: notifySet(c.NotifyOn)}
}

type memberState struct {
	ID      string `json:"id"`
	SpaceID string `json:"space_id"`
	UserID  string `json:"user_id"`
	Role    string `json:"role"`
}

type channelState struct {
	ID             string `json:"id"`
	Platform       string `json:"platform"`
	Installation   string `json:"installation"`
	ChannelID      string `json:"channel_id"`
	TopicID        string `json:"topic_id"`
	Name           string `json:"name"`
	SpaceID        string `json:"space_id"`
	Enabled        bool   `json:"enabled"`
	ReplyTriggers  bool   `json:"reply_triggers"`
	AllowProposals bool   `json:"allow_proposals"`
	AllowForeign   bool   `json:"allow_foreign"`
	InquiryAccess  string `json:"inquiry_access"`
	Notify         bool   `json:"notify"`
	MembersOnly    *bool  `json:"members_only"`
}

func channelStateOf(b Binding) channelState {
	return channelState{b.ID, b.Platform, b.Installation, b.ChannelID, b.TopicID, b.Name, b.SpaceID, b.Enabled, b.ReplyTriggers, b.AllowProposals, b.AllowForeign, b.InquiryAccess, b.Notify, b.MembersOnly}
}

func (c channelState) input() BindingInput {
	return BindingInput{c.Platform, c.Installation, c.ChannelID, c.TopicID, c.Name, c.SpaceID, c.Enabled, c.ReplyTriggers, c.AllowProposals, c.AllowForeign, c.InquiryAccess, c.Notify, c.MembersOnly}
}

func text(doc string) *schema.Attribute {
	return &schema.Attribute{Type: schema.TypeString, Required: true, Description: doc}
}

func fixed(doc string) *schema.Attribute {
	a := text(doc)
	a.ReplaceOnChange = true
	return a
}

func optional(def any, doc string) *schema.Attribute {
	a := &schema.Attribute{Type: schema.TypeString, Optional: true, Computed: true, Default: def, Description: doc}
	if _, ok := def.(bool); ok {
		a.Type = schema.TypeBool
	}
	return a
}

func id(doc string) *schema.Attribute {
	return &schema.Attribute{Type: schema.TypeString, Computed: true, Stable: true, Description: doc}
}

func oneOf(a *schema.Attribute, values ...string) *schema.Attribute {
	a.Validators = &schema.Validators{OneOf: values}
	return a
}

const perms = "The token needs `terralink:manage` and `spaces:manage`."

//nolint:funlen // three schemas
func (s *Service) terralink(l *link.Link) error {
	res := func(n string) string { return "tl_" + config.Ident() + "_" + n }
	err := terralink.CRUD[spaceState]{What: "a space", Read: identity.SpacesManage, Write: identity.SpacesManage, Log: s.log,
		Schema: schema.Resource{
			Docs: schema.Docs{Summary: "A SpaceMan space people work with.", Category: "Spaces", DescriptionMD: perms + " Removing a space that has tasks only disables it: its tasks stay, and nothing ever changes in SpaceMan. Import it to manage it again.",
				Examples: []schema.Example{{HCL: `resource "` + res("space") + `" "orbit" {
  spaceman_space_id = "spc_01m9d27ymwed59kcc8p0yftccw"
  slug              = "orbit"
  name              = "Orbit"
  task_prefix       = "ORB"
  inquiry_access    = "project_summary"
  knowledge = [
    { role = "control", pattern = "README.md", level = "project_summary" },
  ]
  notify_on = ["question", "approved", "rejected", "completed"]
}`}}},
			Identity: schema.Identity{Attributes: []string{"id"}, ImportIDDescription: "the space's ID or slug"}, Lifecycle: schema.Lifecycle{Update: true, Import: true},
			Attributes: map[string]*schema.Attribute{
				"id": id("The space's ID."), "spaceman_space_id": text("ID of the space in SpaceMan. It cannot change once there are tasks."), "slug": text("Name in addresses."), "name": text("Name for people."),
				"task_prefix": text("Start of task keys, such as ORB. It cannot change once there are tasks."), "description": optional("", "What it is about."),
				"icon": optional("", "Name of an icon."), "color": optional("", "A color such as #3b82f6."), "enabled": optional(true, "Whether people can use it."),
				"participation":   oneOf(optional(MembersOnly, "Who takes part through a connected channel: members only, or whoever is in the channel."), MembersOnly, ChannelParticipants),
				"allow_proposals": optional(true, "Whether tasks may be proposed."),
				"inquiry_access":  oneOf(optional("board_only", "The most the assistant may tell anybody."), levels...),
				"instructions":    optional("", "Added to the assistant's instructions."),
				"knowledge": {Type: schema.TypeList, Optional: true, Description: "Files of SpaceMan role memory the assistant may read.", Element: &schema.TypeSpec{Type: schema.TypeObject, Fields: map[string]*schema.TypeSpec{
					"role": {Type: schema.TypeString}, "pattern": {Type: schema.TypeString}, "level": {Type: schema.TypeString}}}},
				"notify_on": {Type: schema.TypeSet, Element: &schema.TypeSpec{Type: schema.TypeString}, Optional: true, Description: "What people hear about: created (reviewers), question, approved, rejected, delivered, completed (the requester)."},
			}},
		Create: func(ctx context.Context, cfg spaceState) (spaceState, error) {
			sp, err := s.Create(ctx, cfg.input())
			return spaceStateOf(sp, cfg), err
		},
		Get: func(ctx context.Context, prior spaceState) (spaceState, error) {
			sp, err := s.get(ctx, s.st.Read(), prior.ID)
			return spaceStateOf(sp, prior), err
		},
		Update: func(ctx context.Context, cfg, prior spaceState) (spaceState, error) {
			sp, err := s.Update(ctx, prior.ID, cfg.input(), nil)
			return spaceStateOf(sp, cfg), err
		},
		Delete: func(ctx context.Context, prior spaceState) error {
			err := s.Delete(ctx, prior.ID)
			if apperr.CodeOf(err) != apperr.CodeConflict {
				return err
			}
			sp, err := s.get(ctx, s.st.Read(), prior.ID)
			if err != nil {
				return err
			}
			sp.Enabled = false
			_, err = s.Update(ctx, sp.ID, sp.Input, nil)
			return err
		},
		Identify: func(id string) (spaceState, error) { return spaceState{ID: id}, nil },
	}.Add(l, "space")
	if err != nil {
		return err
	}
	err = terralink.CRUD[memberState]{What: "a member", Read: identity.SpacesManage, Write: identity.SpacesManage, Log: s.log,
		Schema: schema.Resource{
			Docs: schema.Docs{Summary: "A member of a space.", Category: "Spaces", DescriptionMD: perms, Examples: []schema.Example{{HCL: `resource "` + res("space_member") + `" "sarah" {
  space_id = ` + res("space") + `.orbit.id
  user_id  = "usr_01m9d27ymwed59kcc8p0yftccw"
  role     = "contributor"
}`}}},
			Identity: schema.Identity{Attributes: []string{"id"}, ImportIDDescription: "space ID, a slash and user ID"}, Lifecycle: schema.Lifecycle{Update: true, Import: true},
			Attributes: map[string]*schema.Attribute{"id": id("Space and user ID with a slash between."), "space_id": fixed("The space's ID."), "user_id": fixed("The user's ID."),
				"role": oneOf(text("viewer reads and asks, contributor also proposes, manager also reviews."), RoleViewer, RoleContributor, RoleManager)}},
		Create: func(ctx context.Context, c memberState) (memberState, error) {
			c.ID = c.SpaceID + "/" + c.UserID
			return c, s.SetMember(ctx, c.SpaceID, c.UserID, c.Role)
		},
		Get: func(ctx context.Context, c memberState) (memberState, error) {
			if space, user, ok := strings.Cut(c.ID, "/"); ok {
				c.SpaceID, c.UserID = space, user
			}
			list, err := s.Members(ctx, c.SpaceID)
			if err != nil {
				return c, err
			}
			for _, m := range list {
				if m.UserID == c.UserID {
					c.ID, c.Role = c.SpaceID+"/"+c.UserID, m.Role
					return c, nil
				}
			}
			return c, apperr.New(apperr.CodeNotFound, "not a member")
		},
		Update: func(ctx context.Context, c, prior memberState) (memberState, error) {
			c.ID = prior.ID
			return c, s.SetMember(ctx, prior.SpaceID, prior.UserID, c.Role)
		},
		Delete: func(ctx context.Context, c memberState) error { return s.SetMember(ctx, c.SpaceID, c.UserID, "") },
		Identify: func(id string) (memberState, error) {
			space, user, ok := strings.Cut(id, "/")
			if !ok {
				return memberState{}, apperr.New(apperr.CodeInvalid, "the import ID is the space's ID, a slash and the user's ID")
			}
			return memberState{SpaceID: space, UserID: user}, nil
		},
	}.Add(l, "space_member")
	if err != nil {
		return err
	}
	return terralink.CRUD[channelState]{What: "a channel", Read: identity.SpacesManage, Write: identity.SpacesManage, Log: s.log,
		Schema: schema.Resource{
			Docs: schema.Docs{Summary: "A Slack or Discord channel, or a Telegram group or topic, connected to a space.", Category: "Spaces",
				DescriptionMD: perms + " Slack always answers mentions only, in the thread, and mentions whoever asked: no attribute changes that.",
				Examples: []schema.Example{{HCL: `resource "` + res("channel") + `" "orbit_chat" {
  platform       = "slack"
  installation   = "T0123ABCD"
  channel_id     = "C0456EFGH"
  space_id       = ` + res("space") + `.orbit.id
  inquiry_access = "project_summary"
}`}}},
			Identity: schema.Identity{Attributes: []string{"id"}, ImportIDDescription: "the channel's ID here, chn_…"}, Lifecycle: schema.Lifecycle{Update: true, Import: true},
			Attributes: map[string]*schema.Attribute{"id": id("The channel's ID here."), "platform": oneOf(fixed("slack, telegram or discord."), "slack", "telegram", "discord"),
				"installation": fixed("Slack workspace ID, Telegram bot ID or Discord application ID."), "channel_id": fixed("Slack channel ID, Telegram chat ID or Discord channel ID."), "topic_id": optional("", "Telegram forum topic; empty: the whole group."),
				"name": optional("", "Name for people."), "space_id": optional("", "The space's ID; empty: not connected."), "enabled": optional(true, "Whether the bot answers there."),
				"reply_triggers":  optional(false, "Telegram and Discord: a reply to the bot addresses it."),
				"allow_proposals": optional(true, "Whether tasks may be proposed there."), "allow_foreign": optional(false, "Slack Connect: answer people of other organizations."),
				"inquiry_access": oneOf(optional("board_only", "What everybody in the channel may read."), levels...), "notify": optional(true, "Tell the channel about its tasks."),
				"members_only": {Type: schema.TypeBool, Optional: true, Computed: true,
					Description: "Only members of the space may ask there, also when the space is open to whoever is in a channel. Left out: true for a new Discord channel, false for another."}}},
		Create: func(ctx context.Context, c channelState) (channelState, error) {
			b, err := s.SaveBinding(ctx, "", c.input(), nil)
			return channelStateOf(b), err
		},
		Get: func(ctx context.Context, c channelState) (channelState, error) {
			b, err := s.Binding(ctx, s.st.Read(), c.ID)
			return channelStateOf(b), err
		},
		Update: func(ctx context.Context, c, prior channelState) (channelState, error) {
			b, err := s.SaveBinding(ctx, prior.ID, c.input(), nil)
			return channelStateOf(b), err
		},
		Delete:   func(ctx context.Context, c channelState) error { return s.DeleteBinding(ctx, c.ID) },
		Identify: func(id string) (channelState, error) { return channelState{ID: id}, nil },
	}.Add(l, "channel")
}
