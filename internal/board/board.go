// Package board holds the tasks people propose, their review, and their
// delivery to SpaceMan. Whatever creates a task (a form, a chat, an MCP
// client) goes through Create, and nothing but Approve, which a signed-in
// reviewer calls, lets one leave for SpaceMan.
package board

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// States of a task.
const (
	Proposed         = "proposed"
	NeedsInformation = "needs_information"
	Ready            = "ready"
	Accepted         = "accepted"
	InSpaceMan       = "in_spaceman"
	Done             = "done"
	Rejected         = "rejected"
	Duplicate        = "duplicate"
	Withdrawn        = "withdrawn"
	Archived         = "archived"
)

// Fixed vocabularies.
//
//nolint:gochecknoglobals // read-only
var (
	States     = []string{Proposed, NeedsInformation, Ready, Accepted, InSpaceMan, Done, Rejected, Duplicate, Withdrawn, Archived}
	Types      = []string{"feature", "bug", "improvement", "investigation", "documentation", "maintenance", "other"}
	Priorities = []string{"low", "normal", "high", "urgent"}
	unapproved = []string{Proposed, NeedsInformation, Ready}
	closed     = []string{Done, Rejected, Duplicate, Withdrawn, Archived}
)

// Unapproved reports whether a task still waits for a decision.
func Unapproved(state string) bool { return slices.Contains(unapproved, state) }

// Input is what somebody asks for.
type Input struct {
	Title       string   `json:"title" minLength:"1" maxLength:"200"`
	Description string   `json:"description" required:"false" maxLength:"50000" doc:"Markdown"`
	Type        string   `json:"type" enum:"feature,bug,improvement,investigation,documentation,maintenance,other"`
	Priority    string   `json:"priority" enum:"low,normal,high,urgent" doc:"What the requester suggests; the reviewer decides"`
	Labels      []string `json:"labels" required:"false" maxItems:"20" doc:"Lower-case letters, digits and dashes"`
	Acceptance  []string `json:"acceptance_criteria" required:"false" maxItems:"50"`
}

var labelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func (in *Input) validate() error {
	var v apperr.Validation
	in.Title, in.Description = strings.Join(strings.Fields(in.Title), " "), strings.TrimSpace(in.Description)
	v.Check(in.Title != "" && utf8.RuneCountInString(in.Title) <= 200, "title", "must be 1 to 200 characters")
	v.Check(utf8.RuneCountInString(in.Description) <= 50_000, "description", "must be at most 50000 characters")
	v.Check(slices.Contains(Types, in.Type), "type", "must be one of %s", strings.Join(Types, ", "))
	v.Check(slices.Contains(Priorities, in.Priority), "priority", "must be one of %s", strings.Join(Priorities, ", "))
	labels, acceptance := []string{}, []string{}
	for _, l := range in.Labels {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" && !slices.Contains(labels, l) {
			v.Check(labelRE.MatchString(l), "labels", "%q must be letters, digits and dashes, at most 32", l)
			labels = append(labels, l)
		}
	}
	for _, a := range in.Acceptance {
		if a = strings.Join(strings.Fields(a), " "); a != "" {
			v.Check(utf8.RuneCountInString(a) <= 1000, "acceptance_criteria", "each must be at most 1000 characters")
			acceptance = append(acceptance, a)
		}
	}
	slices.Sort(labels)
	in.Labels, in.Acceptance = labels, acceptance
	v.Check(len(labels) <= 20, "labels", "must be at most 20")
	v.Check(len(acceptance) <= 50, "acceptance_criteria", "must be at most 50")
	return v.Err()
}

// Origin is where a proposal came from.
type Origin struct {
	Source         string // web, api, mcp, slack or telegram
	URL, Message   string
	ConversationID string
	// Key makes creating idempotent: a second Create with it returns the
	// first task.
	Key string
}

// Task is a task of a board.
type Task struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	SpaceID   string `json:"space_id"`
	SpaceSlug string `json:"space_slug"`
	SpaceName string `json:"space_name"`
	Input
	SuggestedPriority string `json:"suggested_priority"`
	State             string `json:"state" enum:"proposed,needs_information,ready,accepted,in_spaceman,done,rejected,duplicate,withdrawn,archived"`
	Revision          int64  `json:"revision"`
	ApprovedRevision  int64  `json:"approved_revision" doc:"0: not approved"`
	DuplicateOf       string `json:"duplicate_of" doc:"Key of the task this one repeats"`
	ReviewerName      string `json:"reviewer_name"`
	RequesterName     string `json:"requester_name"`
	Source            string `json:"source"`
	SourceURL         string `json:"source_url"`
	Mine              bool   `json:"mine" doc:"The caller requested it"`
	Comments          int    `json:"comments"`
	FileCount         int    `json:"file_count"`
	Delivery          string `json:"delivery" enum:"not_submitted,pending,delivering,delivered,retrying,uncertain,failed"`
	NeedsAdmin        bool   `json:"needs_admin" doc:"Nobody knows whether SpaceMan got it: a reviewer must decide"`
	UpstreamState     string `json:"upstream_state" enum:"unknown,received,acknowledged,planned,in_progress,completed,cancelled,failed" doc:"What SpaceMan says about it"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int64     `json:"version"`
	humakit.ETagField

	requesterUser, requesterIdentity, conversationID string
	seq, number                                      int64
}

// VersionOf is the source of the entity tag.
func (t Task) VersionOf() any { return t.Version }

// ConversationID is the conversation the task came from.
func (t Task) ConversationID() string { return t.conversationID }

// Requester returns the account and the chat identity that asked for it.
func (t Task) Requester() (userID, identityID string) { return t.requesterUser, t.requesterIdentity }

func (t Task) ownedBy(a spaces.Actor) bool {
	return a.UserID != "" && t.requesterUser == a.UserID || a.IdentityID != "" && t.requesterIdentity == a.IdentityID
}

func visible(t Task, a spaces.Actor, acc spaces.Access) bool {
	return acc.Read || acc.Own && t.ownedBy(a)
}

// ErrNoTask is what somebody hears about a task they may not see.
//
//nolint:gochecknoglobals // sentinel
var ErrNoTask = apperr.New(apperr.CodeNotFound, "no such task")

// ErrChanged says that somebody was faster.
//
//nolint:gochecknoglobals // sentinel
var ErrChanged = apperr.New(apperr.CodeConflict, "the task has changed since you opened it; look at it again before you decide")

// Service manages tasks.
type Service struct {
	st     *store.Store
	spaces *spaces.Service
	files  *files.Service
	log    *slog.Logger
	url    func() string // where the web application is
	places Places
	wake   chan struct{}
	fetch  chan struct{} // wakes the fetching of handed-over files
}

// New returns the service. url gives the address of the web application.
func New(st *store.Store, sp *spaces.Service, fl *files.Service, log *slog.Logger, url func() string) *Service {
	return &Service{st: st, spaces: sp, files: fl, log: log, url: url, wake: make(chan struct{}, 1), fetch: make(chan struct{}, 1)}
}

// Link is the address of a task in the web application.
func (s *Service) Link(t Task) string {
	return strings.TrimRight(s.url(), "/") + "/spaces/" + t.SpaceSlug + "/tasks/" + t.Key
}

const columns = `t.seq, t.number, t.id, t.task_key, t.space_id, s.slug, s.name, t.title, t.description, t.type, t.priority, t.suggested_priority, t.labels, t.acceptance, t.state,
	t.revision, coalesce(t.approved_revision, 0), coalesce((SELECT d.task_key FROM tasks d WHERE d.id = t.duplicate_of), ''),
	coalesce((SELECT coalesce(nullif(u.display_name, ''), u.username) FROM users u WHERE u.id = t.reviewer_id), ''),
	t.requester_name, coalesce(t.requester_user, ''), coalesce(t.requester_identity, ''), t.source, t.source_url, coalesce(t.conversation_id, ''),
	(SELECT count(*) FROM task_comments c WHERE c.task_id = t.id AND c.space_id = t.space_id AND c.kind <> 'activity'),
	(SELECT count(*) FROM task_files f WHERE f.task_id = t.id), coalesce(d.state, 'not_submitted'), coalesce(d.needs_admin, 0), coalesce(d.upstream_state, 'unknown'), t.created_at, t.updated_at, t.version
	FROM tasks t JOIN spaces s ON s.id = t.space_id LEFT JOIN deliveries d ON d.task_id = t.id AND d.revision = t.approved_revision`

func scan(row func(...any) error) (Task, error) {
	var t Task
	var labels, acceptance string
	var created, updated int64
	if err := row(&t.seq, &t.number, &t.ID, &t.Key, &t.SpaceID, &t.SpaceSlug, &t.SpaceName, &t.Title, &t.Description, &t.Type, &t.Priority, &t.SuggestedPriority, &labels, &acceptance,
		&t.State, &t.Revision, &t.ApprovedRevision, &t.DuplicateOf, &t.ReviewerName, &t.RequesterName, &t.requesterUser, &t.requesterIdentity, &t.Source, &t.SourceURL,
		&t.conversationID, &t.Comments, &t.FileCount, &t.Delivery, &t.NeedsAdmin, &t.UpstreamState, &created, &updated, &t.Version); err != nil {
		return t, err
	}
	t.CreatedAt, t.UpdatedAt = sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated)
	t.SetETag(humakit.ETag(t.Version))
	return t, errors.Join(json.Unmarshal([]byte(labels), &t.Labels), json.Unmarshal([]byte(acceptance), &t.Acceptance))
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Find returns a task by ID or by any key it has had, without asking who
// wants to know.
func (s *Service) Find(ctx context.Context, q querier, ref string) (Task, error) {
	t, err := scan(q.QueryRowContext(ctx, `SELECT `+columns+` WHERE t.id = ?1 OR t.id = (SELECT task_id FROM task_keys WHERE task_key = upper(?1))`, strings.TrimSpace(ref)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNoTask
	}
	return t, err
}

// view is a task somebody opened: they may see it.
type view struct {
	Task
	space spaces.Space
	acc   spaces.Access
}

// open returns a task the scope may see. A task of another space does not
// exist for it.
func (s *Service) open(ctx context.Context, q querier, sc spaces.Scope, ref string) (view, error) {
	t, err := s.Find(ctx, q, ref)
	if err != nil {
		return view{}, err
	}
	if t.SpaceID != sc.SpaceID {
		return view{}, ErrNoTask
	}
	sp, acc, err := sc.Look(ctx, q)
	if err != nil {
		return view{}, err
	}
	t.Mine = t.ownedBy(sc.Actor)
	if !visible(t, sc.Actor, acc) {
		return view{}, ErrNoTask
	}
	return view{t, sp, acc}, nil
}

// Get returns a task of the scope's space.
func (s *Service) Get(ctx context.Context, sc spaces.Scope, ref string) (Task, error) {
	v, err := s.open(ctx, s.st.Read(), sc, ref)
	return v.Task, err
}

// Event is what is published about a task: nothing people wrote.
type Event struct {
	ID            string `json:"id"`
	Key           string `json:"key"`
	Space         string `json:"space"`
	State         string `json:"state"`
	Type          string `json:"type"`
	Priority      string `json:"priority"`
	Revision      int64  `json:"revision"`
	Source        string `json:"source"`
	UpstreamState string `json:"upstream_state,omitempty"`
	CorrelationID string `json:"correlation_id,omitempty"`
}

// record audits a change of a task, publishes it and writes it to the task's
// history.
func (s *Service) record(ctx context.Context, tx *sqlitedb.Tx, action string, t Task, by, said string, details map[string]any) error {
	if said != "" {
		if err := s.say(ctx, tx, t, "activity", by, "", said); err != nil {
			return err
		}
	}
	if details == nil {
		details = map[string]any{}
	}
	details["space"], details["revision"], details["state"] = t.SpaceSlug, t.Revision, t.State
	e := Event{ID: t.ID, Key: t.Key, Space: t.SpaceSlug, State: t.State, Type: t.Type, Priority: t.Priority, Revision: t.Revision, Source: t.Source, UpstreamState: t.UpstreamState}
	if t.ApprovedRevision > 0 {
		e.CorrelationID = correlation(t.ID, t.ApprovedRevision)
	}
	return s.st.Record(ctx, tx, store.Change{Kind: "task", Action: action, ID: t.ID, Name: t.Key, Version: t.Version, Details: details, Event: e})
}

func (s *Service) say(ctx context.Context, tx *sqlitedb.Tx, t Task, kind, by, byID, body string) error {
	id, err := ulid.NewPrefixed("cmt")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO task_comments (id, task_id, space_id, kind, author, author_id, body, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, t.ID, t.SpaceID, kind, by, byID, body, tx.NowMillis())
	return err
}

func index(ctx context.Context, tx *sqlitedb.Tx, taskID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM task_search WHERE rowid = (SELECT seq FROM tasks WHERE id = ?)`, taskID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO task_search (rowid, task_key, title, description, comments) SELECT t.seq, t.task_key, t.title, t.description,
		coalesce((SELECT group_concat(c.body, ' ') FROM task_comments c WHERE c.task_id = t.id AND c.space_id = t.space_id AND c.kind <> 'activity'), '') FROM tasks t WHERE t.id = ?`, taskID)
	return err
}

func number(ctx context.Context, tx *sqlitedb.Tx, sp spaces.Space, taskID string, allocate func(n int64, key string) error) error {
	var n int64
	if err := tx.QueryRowContext(ctx, `UPDATE spaces SET last_number = last_number + 1 WHERE id = ? RETURNING last_number`, sp.ID).Scan(&n); err != nil {
		return err
	}
	key := sp.TaskPrefix + "-" + strconv.FormatInt(n, 10)
	if err := allocate(n, key); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO task_keys (task_key, task_id) VALUES (?, ?)`, key, taskID)
	return err
}

func revise(ctx context.Context, tx *sqlitedb.Tx, taskID, by string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO task_revisions (task_id, revision, space_id, title, description, type, priority, labels, acceptance, files, author, created_at)
		SELECT id, revision, space_id, title, description, type, priority, labels, acceptance,
			(SELECT json_group_array(json_object('id', f.id, 'name', f.name, 'size', f.size, 'sha256', f.sha256) ORDER BY tf.position) FROM task_files tf JOIN files f ON f.id = tf.file_id WHERE tf.task_id = tasks.id),
			?, ? FROM tasks WHERE id = ?`, by, tx.NowMillis(), taskID)
	return err
}

func lists(in Input) (labels, acceptance string, err error) {
	l, err1 := json.Marshal(in.Labels)
	a, err2 := json.Marshal(in.Acceptance)
	return string(l), string(a), errors.Join(err1, err2)
}

func nullable(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

// attached are the files of a task and what changed about them, for its history
// and the audit log.
type attached struct {
	ids, added, removed []string
}

// details are what the audit log keeps: no names.
func (a attached) details(more map[string]any) map[string]any {
	if len(a.ids) > 0 {
		more["files"] = a.ids
	}
	if len(a.added) > 0 {
		more["files_added"] = a.added
	}
	if len(a.removed) > 0 {
		more["files_removed"] = a.removed
	}
	return more
}

// said is the change in words, or "".
func (a attached) said() string {
	count := func(did string, n int) string {
		switch n {
		case 0:
			return ""
		case 1:
			return did + " 1 file"
		}
		return did + " " + strconv.Itoa(n) + " files"
	}
	add, remove := count("added", len(a.added)), count("removed", len(a.removed))
	if add != "" && remove != "" {
		return add + " and " + remove
	}
	return add + remove
}

// attach makes ids the files of a task; nil leaves them as they are. What
// nothing needs any more is deleted at once: somebody may have removed it
// because of what it holds. Files of conversation may be used too, if there is one.
func attach(ctx context.Context, tx *sqlitedb.Tx, taskID, conversation string, by spaces.Actor, ids []string) (a attached, err error) {
	had, err := files.OfTask(ctx, tx, taskID)
	if err != nil {
		return a, err
	}
	a.ids = []string{}
	for _, f := range had {
		a.ids = append(a.ids, f.ID)
	}
	if ids == nil {
		return a, nil
	}
	who := by.UserID
	if who == "" {
		who = by.IdentityID
	}
	if err := files.MayAdd(ctx, tx, taskID, conversation, who, ids); err != nil {
		return a, err
	}
	if err := files.ToTask(ctx, tx, taskID, who, ids); err != nil {
		return a, err
	}
	for _, id := range ids {
		if !slices.Contains(a.ids, id) {
			a.added = append(a.added, id)
		}
	}
	for _, id := range a.ids {
		if !slices.Contains(ids, id) {
			a.removed = append(a.removed, id)
		}
	}
	a.ids = ids
	return a, files.Sweep(ctx, tx)
}

// Create proposes a task with files, which are uploads of the actor or belong to
// the origin's conversation. It never
// approves one, whoever asks. created is false when the origin's key already
// made a task, which is returned.
func (s *Service) Create(ctx context.Context, sc spaces.Scope, in Input, fileIDs []string, o Origin) (t Task, created bool, err error) {
	if err := in.validate(); err != nil {
		return t, false, err
	}
	id, err := ulid.NewPrefixed("tsk")
	if err != nil {
		return t, false, err
	}
	labels, acceptance, err := lists(in)
	if err != nil {
		return t, false, err
	}
	err = s.st.Tx(ctx, "task.create", func(tx *sqlitedb.Tx) error {
		sp, acc, err := sc.Look(ctx, tx)
		if err != nil {
			return err
		}
		if !acc.Propose {
			if !acc.Read && !acc.Own {
				return spaces.ErrNoSpace
			}
			return apperr.New(apperr.CodeForbidden, "you may not propose tasks in %s", sp.Name)
		}
		if o.Key != "" {
			var prior string
			if err := tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE origin_key = ?`, o.Key).Scan(&prior); err == nil {
				if t, err = s.Find(ctx, tx, prior); err != nil {
					return err
				}
				if t.SpaceID != sp.ID || !t.ownedBy(sc.Actor) {
					return apperr.New(apperr.CodeConflict, "the idempotency key belongs to another task")
				}
				t.Mine = true
				return nil
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if err := number(ctx, tx, sp, id, func(n int64, key string) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO tasks (id, space_id, number, task_key, title, description, type, priority, suggested_priority, labels, acceptance, state,
				requester_user, requester_identity, requester_name, source, source_url, source_message, conversation_id, origin_key, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'proposed', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, sp.ID, n, key, in.Title, in.Description, in.Type, in.Priority, in.Priority, labels, acceptance, nullable(sc.Actor.UserID), nullable(sc.Actor.IdentityID),
				sc.Actor.Name, o.Source, o.URL, o.Message, nullable(o.ConversationID), nullable(o.Key), tx.NowMillis(), tx.NowMillis())
			return err
		}); err != nil {
			return err
		}
		with, err := attach(ctx, tx, id, o.ConversationID, sc.Actor, fileIDs)
		if err != nil {
			return err
		}
		if err := errors.Join(revise(ctx, tx, id, sc.Actor.Name), index(ctx, tx, id)); err != nil {
			return err
		}
		if t, err = s.Find(ctx, tx, id); err != nil {
			return err
		}
		t.Mine, created = true, true
		return s.record(ctx, tx, "create", t, sc.Actor.Name, "proposed this", with.details(map[string]any{"source": o.Source}))
	})
	return t, created, err
}

// change runs f on a task the scope may see, in one transaction, and returns
// what became of it.
func (s *Service) change(ctx context.Context, sc spaces.Scope, name, ref string, f func(tx *sqlitedb.Tx, v view) error) (t Task, err error) {
	err = s.st.Tx(ctx, name, func(tx *sqlitedb.Tx) error {
		v, err := s.open(ctx, tx, sc, ref)
		if err != nil {
			return err
		}
		if err := f(tx, v); err != nil {
			return err
		}
		if t, err = s.Find(ctx, tx, v.ID); err != nil {
			return err
		}
		t.Mine = t.ownedBy(sc.Actor)
		return nil
	})
	return t, err
}

func (s *Service) set(ctx context.Context, tx *sqlitedb.Tx, id, state string) (Task, error) {
	// The first time it was closed counts: archiving later does not keep its files longer.
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state = ?, closed_at = CASE WHEN ? THEN coalesce(closed_at, ?) END, updated_at = ?, version = version + 1 WHERE id = ?`,
		state, slices.Contains(closed, state), tx.NowMillis(), tx.NowMillis(), id); err != nil {
		return Task{}, err
	}
	return s.Find(ctx, tx, id)
}

func decided(t Task) error {
	return apperr.New(apperr.CodeConflict, "%s is already %s", t.Key, strings.ReplaceAll(t.State, "_", " "))
}

// Edit replaces what is asked for, as a new revision, while the task waits for
// a decision. The requester and reviewers may. fileIDs are all files it has from
// now on; nil leaves them as they are. check may be nil.
func (s *Service) Edit(ctx context.Context, sc spaces.Scope, ref string, in Input, fileIDs []string, check func(Task) error) (Task, error) {
	if err := in.validate(); err != nil {
		return Task{}, err
	}
	return s.change(ctx, sc, "task.edit", ref, func(tx *sqlitedb.Tx, v view) error {
		if !v.acc.Review && (!v.Mine || !v.acc.Propose) {
			return apperr.New(apperr.CodeForbidden, "only the requester and reviewers may change a proposal; comment instead")
		}
		if check != nil {
			if err := check(v.Task); err != nil {
				return err
			}
		}
		return s.edit(ctx, tx, v, sc.Actor, in, "", fileIDs)
	})
}

// AddFiles adds files of a conversation to a proposal of the actor that nobody
// decided about yet. The caller has checked that the actor may see them.
func (s *Service) AddFiles(ctx context.Context, sc spaces.Scope, ref, conversation string, ids []string) (Task, error) {
	return s.change(ctx, sc, "task.files", ref, func(tx *sqlitedb.Tx, v view) error {
		if !v.Mine || !v.acc.Propose {
			return apperr.New(apperr.CodeForbidden, "only the requester may add files to a proposal here")
		}
		had, err := files.OfTask(ctx, tx, v.ID)
		if err != nil {
			return err
		}
		all := []string{}
		for _, f := range had {
			all = append(all, f.ID)
		}
		for _, id := range ids {
			if !slices.Contains(all, id) {
				all = append(all, id)
			}
		}
		if len(all) == len(had) {
			return nil
		}
		return s.edit(ctx, tx, v, sc.Actor, v.Input, conversation, all)
	})
}

func (s *Service) edit(ctx context.Context, tx *sqlitedb.Tx, v view, by spaces.Actor, in Input, conversation string, fileIDs []string) error {
	if !Unapproved(v.State) {
		return decided(v.Task)
	}
	labels, acceptance, err := lists(in)
	if err != nil {
		return err
	}
	suggested, state := v.SuggestedPriority, v.State
	if v.Mine {
		suggested = in.Priority
		if state == NeedsInformation {
			state = Ready
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET title = ?, description = ?, type = ?, priority = ?, suggested_priority = ?, labels = ?, acceptance = ?, state = ?,
		revision = revision + 1, updated_at = ?, version = version + 1 WHERE id = ?`,
		in.Title, in.Description, in.Type, in.Priority, suggested, labels, acceptance, state, tx.NowMillis(), v.ID); err != nil {
		return err
	}
	with, err := attach(ctx, tx, v.ID, conversation, by, fileIDs)
	if err != nil {
		return err
	}
	if err := errors.Join(revise(ctx, tx, v.ID, by.Name), index(ctx, tx, v.ID)); err != nil {
		return err
	}
	t, err := s.Find(ctx, tx, v.ID)
	if err != nil {
		return err
	}
	said := "changed the description to revision " + strconv.FormatInt(t.Revision, 10)
	if about := with.said(); about != "" {
		said = "changed the proposal to revision " + strconv.FormatInt(t.Revision, 10) + ": " + about
	}
	return s.record(ctx, tx, "update", t, by.Name, said, with.details(map[string]any{}))
}

// Comment adds a comment. An answer of the requester to a question puts the
// task back in front of the reviewers.
func (s *Service) Comment(ctx context.Context, sc spaces.Scope, ref, body string) (Task, error) {
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > 10_000 {
		return Task{}, apperr.New(apperr.CodeInvalid, "a comment must be 1 to 10000 characters")
	}
	return s.change(ctx, sc, "task.comment", ref, func(tx *sqlitedb.Tx, v view) error {
		if !v.acc.Propose && !v.acc.Review && !v.Mine {
			return apperr.New(apperr.CodeForbidden, "you may not comment in %s", v.space.Name)
		}
		by := sc.Actor
		id := by.UserID
		if id == "" {
			id = by.IdentityID
		}
		if err := s.say(ctx, tx, v.Task, "comment", by.Name, id, body); err != nil {
			return err
		}
		state := v.State
		if state == NeedsInformation && v.Mine {
			state = Ready
		}
		t, err := s.set(ctx, tx, v.ID, state)
		if err != nil {
			return err
		}
		return errors.Join(index(ctx, tx, v.ID), s.record(ctx, tx, "commented", t, by.Name, "", nil))
	})
}

// Withdraw takes a proposal back. Only the requester may.
func (s *Service) Withdraw(ctx context.Context, sc spaces.Scope, ref string) (Task, error) {
	return s.change(ctx, sc, "task.withdraw", ref, func(tx *sqlitedb.Tx, v view) error {
		if !v.Mine {
			return apperr.New(apperr.CodeForbidden, "only the requester may withdraw a proposal")
		}
		if !Unapproved(v.State) {
			return decided(v.Task)
		}
		t, err := s.set(ctx, tx, v.ID, Withdrawn)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, "withdrawn", t, sc.Actor.Name, "withdrew this", nil)
	})
}

// Entry is a comment or an event in a task's history.
type Entry struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind" enum:"comment,question,activity"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// Review is a decision about a task.
type Review struct {
	Decision     string    `json:"decision"`
	Revision     int64     `json:"revision"`
	ReviewerName string    `json:"reviewer_name"`
	Priority     string    `json:"priority"`
	Comment      string    `json:"comment"`
	CreatedAt    time.Time `json:"created_at"`
}

// Revision is an earlier wording of a task.
type Revision struct {
	Revision int64  `json:"revision"`
	Author   string `json:"author"`
	Input
	Files     []files.Named `json:"files" doc:"The files it had, also those that are gone by now"`
	CreatedAt time.Time     `json:"created_at"`
}

// Reference is something in SpaceMan that came of a task.
type Reference struct {
	Kind      string    `json:"kind" doc:"Such as inbox_item or task"`
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Status    string    `json:"status" doc:"SpaceMan's own word"`
	CheckedAt time.Time `json:"checked_at"`
}

// DeliveryInfo is how far an approved task got.
type DeliveryInfo struct {
	State          string      `json:"state"`
	NeedsAdmin     bool        `json:"needs_admin"`
	CorrelationID  string      `json:"correlation_id"`
	Attempts       int         `json:"attempts"`
	LastError      string      `json:"last_error" doc:"For reviewers"`
	NextAttemptAt  time.Time   `json:"next_attempt_at,omitzero"`
	DeliveredAt    time.Time   `json:"delivered_at,omitzero"`
	UpstreamState  string      `json:"upstream_state"`
	UpstreamReason string      `json:"upstream_reason"`
	CheckedAt      time.Time   `json:"checked_at,omitzero" doc:"When SpaceMan was last asked"`
	References     []Reference `json:"references"`
	// Files are those that go with it, or went.
	Files []DeliveryFile `json:"files"`
}

// DeliveryFile is a file on its way to SpaceMan.
type DeliveryFile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Uploaded bool   `json:"uploaded" doc:"SpaceMan has it"`
}

// Detail is a task with everything that happened to it.
type Detail struct {
	Task
	Files     []files.File  `json:"files"`
	Access    spaces.Access `json:"access"`
	History   []Entry       `json:"history"`
	Reviews   []Review      `json:"reviews"`
	Revisions []Revision    `json:"revisions"`
	Submitted *DeliveryInfo `json:"submitted,omitempty"`
	Result    *Result       `json:"result,omitempty" doc:"What the agents wrote at the end. Only reviewers in the web application get it, until they release something."`
	Releases  []Release     `json:"releases" doc:"What the requester was told came of it"`
	// Handed is left out for everybody but a reviewer, also when there is nothing.
	Handed []Handed `json:"handed_files,omitempty" doc:"Files an agent handed over in SpaceMan for the requester. Only reviewers in the web application get them."`
}

// Detail returns a task with its history.
func (s *Service) Detail(ctx context.Context, sc spaces.Scope, ref string) (d Detail, err error) {
	q := s.st.Read()
	v, err := s.open(ctx, q, sc, ref)
	if err != nil {
		return d, err
	}
	d.Task, d.Access = v.Task, v.acc
	// Read after the task, so they are never older than the version that a
	// decision names.
	if d.Files, err = files.OfTask(ctx, q, v.ID); err != nil {
		return d, err
	}
	if d.History, err = s.history(ctx, q, v.Task, `''`); err != nil {
		return d, err
	}
	rows, err := q.QueryContext(ctx, `SELECT decision, revision, reviewer_name, priority, comment, created_at FROM task_reviews WHERE task_id = ? AND space_id = ? ORDER BY created_at, id`, v.ID, v.SpaceID)
	if d.Reviews, err = store.Collect(rows, err, func(r *sql.Rows) (x Review, err error) {
		var at int64
		err = r.Scan(&x.Decision, &x.Revision, &x.ReviewerName, &x.Priority, &x.Comment, &at)
		x.CreatedAt = sqlitedb.FromMillis(at)
		return x, err
	}); err != nil {
		return d, err
	}
	rows, err = q.QueryContext(ctx, `SELECT revision, author, title, description, type, priority, labels, acceptance, files, created_at FROM task_revisions WHERE task_id = ? AND space_id = ? ORDER BY revision DESC`, v.ID, v.SpaceID)
	if d.Revisions, err = store.Collect(rows, err, func(r *sql.Rows) (x Revision, err error) {
		var at int64
		var labels, acceptance, attached string
		err = r.Scan(&x.Revision, &x.Author, &x.Title, &x.Description, &x.Type, &x.Priority, &labels, &acceptance, &attached, &at)
		x.CreatedAt = sqlitedb.FromMillis(at)
		return x, errors.Join(err, json.Unmarshal([]byte(labels), &x.Labels), json.Unmarshal([]byte(acceptance), &x.Acceptance), json.Unmarshal([]byte(attached), &x.Files))
	}); err != nil {
		return d, err
	}
	if d.Submitted, err = s.submitted(ctx, q, v); err != nil {
		return d, err
	}
	if v.reviewer(sc) == nil {
		if d.Result, err = result(ctx, q, v.ID); err != nil {
			return d, err
		}
		if d.Handed, err = handed(ctx, q, v.ID); err != nil {
			return d, err
		}
	}
	d.Releases, err = releases(ctx, q, v.ID, v.reviewer(sc) == nil)
	return d, err
}

// Discussion returns the comments and questions of a task.
func (s *Service) Discussion(ctx context.Context, sc spaces.Scope, ref string) ([]Entry, error) {
	v, err := s.open(ctx, s.st.Read(), sc, ref)
	if err != nil {
		return nil, err
	}
	return s.history(ctx, s.st.Read(), v.Task, `'activity'`)
}

func (s *Service) history(ctx context.Context, q querier, t Task, without string) ([]Entry, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, kind, author, body, created_at FROM task_comments WHERE task_id = ? AND space_id = ? AND kind <> `+without+` ORDER BY created_at, id`, t.ID, t.SpaceID)
	return store.Collect(rows, err, func(r *sql.Rows) (e Entry, err error) {
		var at int64
		err = r.Scan(&e.ID, &e.Kind, &e.Author, &e.Body, &at)
		e.CreatedAt = sqlitedb.FromMillis(at)
		return e, err
	})
}

func (s *Service) submitted(ctx context.Context, q querier, v view) (*DeliveryInfo, error) {
	var d DeliveryInfo
	var id, item string
	var next int64
	var delivered, checked sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT id, state, needs_admin, correlation_id, attempts, last_error, next_attempt_at, delivered_at, upstream_state, upstream_reason, checked_at, inbox_item_id
		FROM deliveries WHERE task_id = ? AND revision = ?`, v.ID, v.ApprovedRevision).
		Scan(&id, &d.State, &d.NeedsAdmin, &d.CorrelationID, &d.Attempts, &d.LastError, &next, &delivered, &d.UpstreamState, &d.UpstreamReason, &checked, &item)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // not submitted
	}
	if err != nil {
		return nil, err
	}
	if d.State == stateRetrying || d.State == statePending {
		d.NextAttemptAt = sqlitedb.FromMillis(next)
	}
	if delivered.Valid {
		d.DeliveredAt = sqlitedb.FromMillis(delivered.Int64)
	}
	if checked.Valid {
		d.CheckedAt = sqlitedb.FromMillis(checked.Int64)
	}
	rows, err := q.QueryContext(ctx, `SELECT f.id, f.name, r.attachment_id <> '' FROM delivery_files r JOIN files f ON f.id = r.file_id WHERE r.delivery_id = ? ORDER BY r.position`, id)
	if d.Files, err = store.Collect(rows, err, func(r *sql.Rows) (x DeliveryFile, err error) {
		err = r.Scan(&x.ID, &x.Name, &x.Uploaded)
		return x, err
	}); err != nil {
		return nil, err
	}
	d.References = []Reference{}
	if !v.acc.Review && !v.acc.Manage {
		d.LastError = "" // may name hosts
		return &d, nil
	}
	rows, err = q.QueryContext(ctx, `SELECT kind, ref_id, title, status, checked_at FROM upstream_references WHERE delivery_id = ? ORDER BY kind, ref_id`, id)
	d.References, err = store.Collect(rows, err, func(r *sql.Rows) (x Reference, err error) {
		var at int64
		err = r.Scan(&x.Kind, &x.ID, &x.Title, &x.Status, &at)
		x.CheckedAt = sqlitedb.FromMillis(at)
		return x, err
	})
	return &d, err
}
