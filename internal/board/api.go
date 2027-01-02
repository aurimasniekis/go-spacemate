package board

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/humakit"

	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/httpapi"
	"github.com/aurimasniekis/go-spacemate/internal/identity"
	"github.com/aurimasniekis/go-spacemate/internal/modules"
	"github.com/aurimasniekis/go-spacemate/internal/publish"
	"github.com/aurimasniekis/go-spacemate/internal/scheduler"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

// Module returns the feature.
func (s *Service) Module() modules.Module {
	event := func(name, what string) publish.EventType {
		return publish.EventType{Name: "task." + name, Description: what}
	}
	return modules.Module{
		ID: "tasks",
		Permissions: []identity.Permission{
			{Permission: identity.TasksRead, Label: "See the tasks of one's spaces", From: identity.RoleViewer},
			{Permission: identity.TasksPropose, Label: "Propose tasks and comment", From: identity.RoleViewer},
			{Permission: identity.TasksReview, Label: "Review and approve tasks in the spaces one manages", From: identity.RoleEditor},
		},
		Operations: s.operations,
		Kinds:      map[string]rbac.Permission{"task": identity.TasksRead},
		Visible: map[string]func(context.Context, string) bool{"task": func(ctx context.Context, id string) bool {
			sc, err := s.locate(ctx, id)
			if err != nil {
				return false
			}
			_, err = s.Get(ctx, sc, id)
			return err == nil
		}},
		Events: []publish.EventType{
			event("created", "A task was proposed."), event("updated", "A proposal was reworded."), event("commented", "Somebody commented on a task."),
			event("ready", "A proposal is ready for review."), event("information_requested", "A reviewer asked the requester a question."),
			event("approved", "A reviewer approved a revision for SpaceMan."), event("rejected", "A reviewer declined a proposal."),
			event("duplicate", "A proposal was closed in favor of another."), event("moved", "A proposal went to another space."),
			event("withdrawn", "The requester took a proposal back."), event("reopened", "A closed proposal came back."), event("archived", "A task was put away."),
			event("delivered", "SpaceMan has an approved task in its inbox."), event("delivery_failed", "An approved task needs a reviewer: SpaceMan refused it, or nobody knows whether it arrived."),
			event("progress", "SpaceMan's view of a task changed."), event("completed", "SpaceMan completed a task."),
			event("released", "A reviewer told the requester what came of a task. The text is not in the event."),
		},
		Routes:  []modules.Route{{Pattern: "GET /tasks/{id}/files/{file}", Rule: httpapi.Can(identity.TasksRead), Handler: http.HandlerFunc(s.download)}},
		Jobs:    []scheduler.Job{{Name: "follow-tasks", Description: "Asks SpaceMan what became of delivered tasks.", Every: time.Minute, Run: s.Follow}},
		Workers: []func(context.Context){s.Deliver, s.Fetch},
	}
}

// locate returns the scope of the caller in the space of a task.
func (s *Service) locate(ctx context.Context, ref string) (spaces.Scope, error) {
	a, err := spaces.Caller(ctx)
	if err != nil {
		return spaces.Scope{}, err
	}
	t, err := s.Find(ctx, s.st.Read(), ref)
	if err != nil {
		return spaces.Scope{}, err
	}
	return s.spaces.Direct(a, t.SpaceID), nil
}

// download answers with a file of a task to whoever may open the task now: after
// a move these are the people of the new space.
func (s *Service) download(w http.ResponseWriter, r *http.Request) {
	ctx, ref := r.Context(), r.PathValue("id")
	sc, err := s.locate(ctx, ref)
	var v view
	if err == nil {
		v, err = s.open(ctx, s.st.Read(), sc, ref)
	}
	var f files.File
	if err == nil {
		f, err = s.files.InTask(ctx, v.ID, r.PathValue("file"))
		if apperr.CodeOf(err) == apperr.CodeNotFound {
			f, err = s.files.Released(ctx, v.ID, r.PathValue("file"))
		}
		// What was handed over in SpaceMan is for reviewers; to anybody else
		// there is no such file.
		if apperr.CodeOf(err) == apperr.CodeNotFound && v.reviewer(sc) == nil {
			f, err = s.files.HandedOver(ctx, v.ID, r.PathValue("file"))
		}
	}
	if err != nil {
		_ = apperr.WriteProblem(w, r, err)
		return
	}
	s.files.Serve(w, r, sc.Actor.UserID, f, r.URL.Query().Get("preview") == "true")
}

// reach returns the caller's scopes: one space, or all there are.
func (s *Service) reach(ctx context.Context, space string, review bool) ([]spaces.Scope, error) {
	a, err := spaces.Caller(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.spaces.For(ctx, a)
	if err != nil {
		return nil, err
	}
	out := []spaces.Scope{}
	for _, sp := range list {
		if (space == "" || space == sp.ID || space == sp.Slug) && (!review || sp.Access.Review) {
			out = append(out, s.spaces.Direct(a, sp.ID))
		}
	}
	if space != "" && len(out) == 0 && !review {
		return nil, spaces.ErrNoSpace
	}
	return out, nil
}

// at runs f with the caller's scope for a task.
func at[T any](ctx context.Context, s *Service, ref string, f func(spaces.Scope) (T, error)) (T, error) {
	sc, err := s.locate(ctx, ref)
	if err != nil {
		var none T
		return none, err
	}
	return f(sc)
}

type listInput struct {
	humakit.PageParams
	Space     string   `query:"space" doc:"ID or slug; leave out for all your spaces"`
	Q         string   `query:"q" maxLength:"200" doc:"Words of the key, title, description or comments"`
	State     []string `query:"state,explode" enum:"proposed,needs_information,ready,accepted,in_spaceman,done,rejected,duplicate,withdrawn,archived"`
	Type      string   `query:"type" enum:"feature,bug,improvement,investigation,documentation,maintenance,other"`
	Priority  string   `query:"priority" enum:"low,normal,high,urgent"`
	Label     string   `query:"label"`
	Requester string   `query:"requester" doc:"Name of the requester"`
	Mine      bool     `query:"mine" doc:"Only what I requested"`
	Review    bool     `query:"review" doc:"Only of spaces I review"`
	Sort      string   `query:"sort" enum:"updated_at,-updated_at,created_at,-created_at,priority,-priority" default:"-updated_at" doc:"A dash sorts descending"`
}

// ProposalInput proposes a task through the API.
type ProposalInput struct {
	Input
	FileIDs        []string `json:"file_ids,omitempty" maxItems:"100" doc:"Files you uploaded, in this order"`
	IdempotencyKey string   `json:"idempotency_key" required:"false" maxLength:"128" doc:"Send the same key when you try again, and no second task is made"`
}

// EditInput rewords a proposal through the API.
type EditInput struct {
	Input
	FileIDs []string `json:"file_ids,omitempty" maxItems:"100" doc:"All files the task has from now on: those it has and files you uploaded, in this order. Leave it out to keep them as they are; an empty list removes all."`
}

// CommentInput is a comment.
type CommentInput struct {
	Body string `json:"body" minLength:"1" maxLength:"10000" doc:"Markdown"`
}

// DuplicateInput closes a proposal in favor of another.
type DuplicateInput struct {
	Decision
	Of string `json:"of" doc:"Key of the original task"`
}

// MoveInput gives a proposal to another space.
type MoveInput struct {
	Decision
	SpaceID string `json:"space_id"`
}

// StatusAnswer is how far a task is, in few words.
type StatusAnswer struct {
	Key           string    `json:"key"`
	Title         string    `json:"title"`
	State         string    `json:"state"`
	Delivery      string    `json:"delivery"`
	UpstreamState string    `json:"upstream_state"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// SpaceOverview is a space on the home page.
type SpaceOverview struct {
	SpaceID string `json:"space_id"`
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	Color   string `json:"color"`
	Icon    string `json:"icon"`
	Counts  Counts `json:"counts" doc:"Tasks by state"`
}

// Overview is the home page.
type Overview struct {
	Spaces     []SpaceOverview `json:"spaces"`
	ToReview   int             `json:"to_review" doc:"Proposals that wait for a decision in the spaces I review"`
	Needs      []Task          `json:"needs" doc:"My tasks that wait for my answer"`
	Mine       []Task          `json:"mine" doc:"My latest tasks"`
	Deliveries []Task          `json:"deliveries" doc:"Approved tasks I review that did not reach SpaceMan yet"`
	Activity   []ActivityEntry `json:"activity"`
}

func (s *Service) overview(ctx context.Context) (o Overview, err error) {
	o = Overview{Spaces: []SpaceOverview{}, Needs: []Task{}, Mine: []Task{}, Deliveries: []Task{}, Activity: []ActivityEntry{}}
	a, err := spaces.Caller(ctx)
	if err != nil {
		return o, err
	}
	list, err := s.spaces.For(ctx, a)
	if err != nil {
		return o, err
	}
	all, review := []spaces.Scope{}, []spaces.Scope{}
	for _, sp := range list {
		sc := s.spaces.Direct(a, sp.ID)
		n, err := s.Count(ctx, sc)
		if err != nil {
			return o, err
		}
		o.Spaces, all = append(o.Spaces, SpaceOverview{sp.ID, sp.Slug, sp.Name, sp.Color, sp.Icon, n}), append(all, sc)
		if sp.Access.Review {
			review = append(review, sc)
			o.ToReview += n[Proposed] + n[Ready]
		}
	}
	page := func(in []spaces.Scope, q Query, n int) []Task {
		if err != nil || len(in) == 0 {
			return []Task{}
		}
		var p humakit.Page[Task]
		p, err = s.List(ctx, in, q, humakit.PageParams{Limit: n})
		return p.Items
	}
	o.Needs = page(all, Query{Mine: true, States: []string{NeedsInformation}}, 10)
	o.Mine = page(all, Query{Mine: true}, 8)
	o.Deliveries = page(review, Query{States: []string{Accepted}}, 10)
	if err == nil {
		o.Activity, err = s.Activity(ctx, all, time.Time{}, 12)
	}
	return o, err
}

//nolint:funlen // one declaration after the other
func (s *Service) operations(ops *httpapi.Operations) {
	read, propose, review := httpapi.Can(identity.TasksRead), httpapi.Can(identity.TasksPropose), httpapi.Can(identity.TasksReview)
	tags, reviews := []string{"Tasks"}, []string{"Review"}
	ops.Document(huma.Operation{OperationID: "get-task-file", Method: http.MethodGet, Path: "/tasks/{id}/files/{file}", Summary: "Download a file of a task", Tags: tags,
		Description: "Images are shown; everything else is a download.",
		Parameters:  []*huma.Param{{Name: "preview", In: "query", Description: "Of an image: a copy of at most 2000 pixels", Schema: &huma.Schema{Type: "boolean"}}},
	}, read, http.StatusOK, nil)
	httpapi.Add(ops, huma.Operation{OperationID: "list-tasks", Method: http.MethodGet, Path: "/tasks", Summary: "List tasks", Tags: tags}, read,
		func(ctx context.Context, in *listInput) (*httpapi.Body[humakit.Page[Task]], error) {
			sc, err := s.reach(ctx, in.Space, in.Review)
			if err != nil {
				return nil, err
			}
			return httpapi.BodyOf(s.List(ctx, sc, Query{Search: in.Q, States: in.State, Type: in.Type, Priority: in.Priority, Label: in.Label, Mine: in.Mine, Requester: in.Requester, Sort: in.Sort}, in.PageParams))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "search-tasks", Method: http.MethodGet, Path: "/tasks/search", Summary: "Find tasks by words or key", Tags: tags}, read,
		func(ctx context.Context, in *struct {
			Q     string `query:"q" required:"true" minLength:"1" maxLength:"200"`
			Space string `query:"space" doc:"ID or slug; leave out for all your spaces"`
		}) (*httpapi.List[Task], error) {
			sc, err := s.reach(ctx, in.Space, false)
			if err != nil {
				return nil, err
			}
			p, err := s.List(ctx, sc, Query{Search: in.Q}, humakit.PageParams{Limit: 20})
			return httpapi.ListOf(p.Items, err)
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-task", Method: http.MethodGet, Path: "/tasks/{id}", Summary: "Get a task with its history", Description: "By ID or key, such as ORB-42.", Tags: tags}, read,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.Versioned[Detail], error) {
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Detail, error) { return s.Detail(ctx, sc, in.ID) }))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-task-status", Method: http.MethodGet, Path: "/tasks/{id}/status", Summary: "How far a task is", Tags: tags}, read,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.Body[StatusAnswer], error) {
			t, err := at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) { return s.Get(ctx, sc, in.ID) })
			return httpapi.BodyOf(StatusAnswer{t.Key, t.Title, t.State, t.Delivery, t.UpstreamState, t.UpdatedAt}, err)
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-task-comments", Method: http.MethodGet, Path: "/tasks/{id}/comments", Summary: "The discussion of a task", Tags: tags}, read,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.List[Entry], error) {
			return httpapi.ListOf(at(ctx, s, in.ID, func(sc spaces.Scope) ([]Entry, error) { return s.Discussion(ctx, sc, in.ID) }))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "list-similar-tasks", Method: http.MethodGet, Path: "/spaces/{id}/similar-tasks", Summary: "Tasks that may ask for the same", Description: "Compares words only. A person decides whether one is a duplicate.", Tags: tags}, read,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Text   string `query:"text" required:"true" minLength:"1" maxLength:"500"`
			Except string `query:"except" doc:"ID of a task to leave out"`
		}) (*httpapi.List[Task], error) {
			sc, err := s.reach(ctx, in.ID, false)
			if err != nil {
				return nil, err
			}
			return httpapi.ListOf(s.Similar(ctx, sc[0], in.Text, in.Except, 5))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "create-task-proposal", Method: http.MethodPost, Path: "/spaces/{id}/tasks", Summary: "Propose a task",
		Description: "A reviewer decides about it in the web application before anything reaches SpaceMan.", Tags: tags, DefaultStatus: http.StatusCreated}, propose,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body ProposalInput
		}) (*httpapi.Versioned[Task], error) {
			sc, err := s.reach(ctx, in.ID, false)
			if err != nil {
				return nil, err
			}
			by := sc[0].Actor
			o := Origin{Source: "web"}
			if by.TokenID != "" {
				if o.Source = "api"; audit.MetaFrom(ctx).Via == "mcp" {
					o.Source = "mcp"
				}
			}
			if in.Body.IdempotencyKey != "" {
				o.Key = "api:" + by.UserID + ":" + in.Body.IdempotencyKey
			}
			if err := s.spaces.Spend(ctx, by); err != nil {
				return nil, err
			}
			t, _, err := s.Create(ctx, sc[0], in.Body.Input, in.Body.FileIDs, o)
			return httpapi.VersionedOf(t, err)
		})
	httpapi.Add(ops, huma.Operation{OperationID: "update-task-proposal", Method: http.MethodPut, Path: "/tasks/{id}", Summary: "Reword a proposal", Description: "Makes a new revision, also when only the files change. Only while nobody has decided.", Tags: tags}, propose,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			humakit.IfMatchInput
			Body EditInput
		}) (*httpapi.Versioned[Task], error) {
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) {
				return s.Edit(ctx, sc, in.ID, in.Body.Input, in.Body.FileIDs, httpapi.Matches[Task](in.IfMatchInput))
			}))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "add-task-comment", Method: http.MethodPost, Path: "/tasks/{id}/comments", Summary: "Comment on a task", Tags: tags}, propose,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body CommentInput
		}) (*httpapi.Versioned[Task], error) {
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) { return s.Comment(ctx, sc, in.ID, in.Body.Body) }))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "withdraw-task-proposal", Method: http.MethodPost, Path: "/tasks/{id}/withdraw", Summary: "Take my proposal back", Tags: tags}, propose,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.Versioned[Task], error) {
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) { return s.Withdraw(ctx, sc, in.ID) }))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "list-activity", Method: http.MethodGet, Path: "/activity", Summary: "What happened lately", Tags: tags}, read,
		func(ctx context.Context, in *struct {
			Space  string    `query:"space" doc:"ID or slug; leave out for all your spaces"`
			Before time.Time `query:"before" doc:"Only what is older"`
			Limit  int       `query:"limit" minimum:"1" maximum:"200" default:"50"`
		}) (*httpapi.List[ActivityEntry], error) {
			sc, err := s.reach(ctx, in.Space, false)
			if err != nil {
				return nil, err
			}
			return httpapi.ListOf(s.Activity(ctx, sc, in.Before, in.Limit))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-overview", Method: http.MethodGet, Path: "/overview", Summary: "The home page", Tags: tags, Extensions: spaces.ByHand()}, read,
		func(ctx context.Context, _ *struct{}) (*httpapi.Body[Overview], error) {
			return httpapi.BodyOf(s.overview(ctx))
		})

	// Decisions. They are no MCP tools, and refuse API tokens besides.
	httpapi.Add(ops, huma.Operation{OperationID: "preview-approval", Method: http.MethodGet, Path: "/tasks/{id}/approval", Summary: "What approving would send to SpaceMan", Tags: reviews, Extensions: spaces.ByHand()}, review,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.Body[Payload], error) {
			return httpapi.BodyOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Payload, error) { return s.Preview(ctx, sc, in.ID) }))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "approve-task", Method: http.MethodPost, Path: "/tasks/{id}/approval", Summary: "Approve a revision and send it to SpaceMan",
		Description: "Only a signed-in reviewer can. The revision and version must be the ones they looked at.", Tags: reviews, Extensions: spaces.ByHand()}, review,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body Approval
		}) (*httpapi.Versioned[Task], error) {
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) { return s.Approve(ctx, sc, in.ID, in.Body) }))
		})
	for _, d := range []struct {
		id, path, summary string
		run               func(context.Context, spaces.Scope, string, Decision) (Task, error)
	}{
		{"mark-task-ready", "ready", "Mark a proposal ready for review", s.MarkReady},
		{"request-task-information", "question", "Ask the requester a question", s.RequestInformation},
		{"reject-task", "reject", "Decline a proposal", s.Reject},
		{"archive-task", "archive", "Put a closed task away", s.Archive},
		{"reopen-task", "reopen", "Bring a closed proposal back", s.Reopen},
	} {
		httpapi.Add(ops, huma.Operation{OperationID: d.id, Method: http.MethodPost, Path: "/tasks/{id}/" + d.path, Summary: d.summary, Tags: reviews, Extensions: spaces.ByHand()}, review,
			func(ctx context.Context, in *struct {
				httpapi.ByID
				Body Decision
			}) (*httpapi.Versioned[Task], error) {
				return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) { return d.run(ctx, sc, in.ID, in.Body) }))
			})
	}
	httpapi.Add(ops, huma.Operation{OperationID: "mark-task-duplicate", Method: http.MethodPost, Path: "/tasks/{id}/duplicate", Summary: "Close a proposal in favor of another task", Tags: reviews, Extensions: spaces.ByHand()}, review,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body DuplicateInput
		}) (*httpapi.Versioned[Task], error) {
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) {
				return s.MarkDuplicate(ctx, sc, in.ID, in.Body.Of, in.Body.Decision)
			}))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "move-task", Method: http.MethodPost, Path: "/tasks/{id}/move", Summary: "Give a proposal to another space",
		Description: "It gets a new key there and is reviewed again. Its files go with it. The discussion and its source stay behind.", Tags: reviews, Extensions: spaces.ByHand()}, review,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body MoveInput
		}) (*httpapi.Versioned[Task], error) {
			to, err := s.reach(ctx, in.Body.SpaceID, false)
			if err != nil {
				return nil, err
			}
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) { return s.Move(ctx, sc, to[0], in.ID, in.Body.Decision) }))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "resolve-delivery", Method: http.MethodPost, Path: "/tasks/{id}/delivery", Summary: "Decide about a delivery that stopped", Tags: reviews, Extensions: spaces.ByHand()}, review,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body Resolution
		}) (*httpapi.Versioned[Task], error) {
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) { return s.Resolve(ctx, sc, in.ID, in.Body) }))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "preview-release", Method: http.MethodGet, Path: "/tasks/{id}/releases", Summary: "Where a release would be posted", Tags: reviews, Extensions: spaces.ByHand()}, review,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.Body[ReleasePreview], error) {
			return httpapi.BodyOf(at(ctx, s, in.ID, func(sc spaces.Scope) (ReleasePreview, error) { return s.ReleasePlace(ctx, sc, in.ID) }))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "release-result", Method: http.MethodPost, Path: "/tasks/{id}/releases", Summary: "Tell the requester what came of a task",
		Description: "Only a signed-in reviewer can. The text, and the files chosen of what an agent handed over, are shown on the task and posted where it was asked for.", Tags: reviews, Extensions: spaces.ByHand()}, review,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body ReleaseInput
		}) (*httpapi.Versioned[Task], error) {
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) { return s.Release(ctx, sc, in.ID, in.Body) }))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "resolve-release", Method: http.MethodPost, Path: "/tasks/{id}/releases/{release}", Summary: "Decide about a release that was not posted", Tags: reviews, Extensions: spaces.ByHand()}, review,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Release string `path:"release"`
			Body    ReleaseDecision
		}) (*httpapi.Versioned[Task], error) {
			return httpapi.VersionedOf(at(ctx, s, in.ID, func(sc spaces.Scope) (Task, error) {
				return s.ResolveRelease(ctx, sc, in.ID, in.Release, in.Body)
			}))
		})
}

// ParseType and ParsePriority read words people and models write.
func ParseType(s string) string {
	if s = strings.ToLower(strings.TrimSpace(s)); slices.Contains(Types, s) {
		return s
	}
	return "other"
}

// ParsePriority reads a priority; anything unknown is normal.
func ParsePriority(s string) string {
	if s = strings.ToLower(strings.TrimSpace(s)); slices.Contains(Priorities, s) {
		return s
	}
	return "normal"
}
