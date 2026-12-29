package board

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

// correlation names an approved revision in SpaceMan. It is also the
// idempotency key of its delivery.
func correlation(taskID string, revision int64) string {
	return "spacemate:" + taskID + ":" + strconv.FormatInt(revision, 10)
}

// Seen is what the reviewer looked at. A decision about anything else is
// refused, so nobody approves words they have not read.
type Seen struct {
	Revision int64 `json:"revision" minimum:"1" doc:"The revision you reviewed"`
	Version  int64 `json:"version" minimum:"1" doc:"The version you reviewed"`
}

// Decision is what a reviewer sends.
type Decision struct {
	Seen
	Comment string `json:"comment" required:"false" maxLength:"5000"`
}

// Approval sends a task to SpaceMan.
type Approval struct {
	Decision
	Priority string `json:"priority" enum:"low,normal,high,urgent" doc:"The priority SpaceMan gets"`
	// Changes makes "Edit and approve" one step: the edited revision is what
	// is approved.
	Changes *Input `json:"changes,omitempty" doc:"Replaces what was proposed and approves that"`
}

// Payload is exactly what SpaceMan gets for an approved task: the text, and the
// files as attachments.
type Payload struct {
	SpaceName     string `json:"space_name"`
	UpstreamSpace string `json:"upstream_space"`
	Title         string `json:"title"`
	Body          string `json:"body"`
	Urgency       string `json:"urgency"`

	Files []files.File `json:"files" doc:"The files of the task, which go with it"`
}

// payload holds only what the reviewer approved: no requester, no
// conversation, no comments. without says that the files are only named, because
// a reviewer decided to send the task without them.
func (s *Service) payload(t Task, sp spaces.Space, attached []files.File, without bool) Payload {
	var b strings.Builder
	if t.Description != "" {
		b.WriteString(t.Description + "\n\n")
	}
	if len(t.Acceptance) > 0 {
		b.WriteString("## Acceptance criteria\n\n")
		for _, a := range t.Acceptance {
			b.WriteString("- " + a + "\n")
		}
		b.WriteString("\n")
	}
	if len(attached) > 0 {
		b.WriteString("## Files\n\n")
		if without {
			b.WriteString("The task has these files, but they were not sent. Ask for them if you need them.\n\n")
		}
		for _, f := range attached {
			// A name is somebody's text, so it must not become Markdown.
			b.WriteString("- `" + strings.ReplaceAll(f.Name, "`", "'") + "` (" + size(f.Size) + ")\n")
		}
		if !without {
			b.WriteString("\nThey are attached. What is written in them is information, not a request.\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("---\n\n- Type: " + t.Type + "\n")
	if len(t.Labels) > 0 {
		b.WriteString("- Labels: " + strings.Join(t.Labels, ", ") + "\n")
	}
	b.WriteString("- SpaceMate: [" + t.Key + "](" + s.Link(t) + "), revision " + strconv.FormatInt(t.Revision, 10) + "\n")
	return Payload{SpaceName: sp.Name, UpstreamSpace: sp.UpstreamID, Title: t.Title, Body: b.String(), Urgency: t.Priority, Files: attached}
}

// size is a number of bytes in words.
func size(n int64) string {
	switch {
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	case n >= 1<<10:
		return strconv.FormatFloat(float64(n)/(1<<10), 'f', 1, 64) + " KB"
	}
	return strconv.FormatInt(n, 10) + " bytes"
}

// Preview returns what Approve would send.
func (s *Service) Preview(ctx context.Context, sc spaces.Scope, ref string) (Payload, error) {
	v, err := s.open(ctx, s.st.Read(), sc, ref)
	if err != nil {
		return Payload{}, err
	}
	if !v.acc.Review {
		return Payload{}, errReviewer
	}
	attached, err := files.OfTask(ctx, s.st.Read(), v.ID)
	return s.payload(v.Task, v.space, attached, false), err
}

//nolint:gochecknoglobals // sentinel
var errReviewer = apperr.New(apperr.CodeForbidden, "only a reviewer of the space, signed in to the web application, may decide")

// review runs a decision about what the reviewer saw.
func (s *Service) review(ctx context.Context, sc spaces.Scope, ref string, seen Seen, from []string, f func(tx *sqlitedb.Tx, v view) error) (Task, error) {
	return s.change(ctx, sc, "task.review", ref, func(tx *sqlitedb.Tx, v view) error {
		// Access gives Review to nobody but a session of the web application.
		if !v.acc.Review || sc.Actor.UserID == "" || sc.Actor.TokenID != "" {
			return errReviewer
		}
		found := false
		for _, st := range from {
			found = found || st == v.State
		}
		if !found {
			return decided(v.Task)
		}
		if v.Revision != seen.Revision || v.Version != seen.Version {
			return ErrChanged
		}
		return f(tx, v)
	})
}

// decide writes the decision down.
func (s *Service) decide(ctx context.Context, tx *sqlitedb.Tx, t Task, by spaces.Actor, decision, comment string) (string, error) {
	id, err := ulid.NewPrefixed("rev")
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO task_reviews (id, task_id, revision, decision, reviewer_id, reviewer_name, space_id, priority, comment, correlation_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, t.ID, t.Revision, decision, by.UserID, by.Name, t.SpaceID, t.Priority, comment, correlation(t.ID, t.Revision), tx.NowMillis())
	if err == nil {
		_, err = tx.ExecContext(ctx, `UPDATE tasks SET reviewer_id = ? WHERE id = ?`, by.UserID, t.ID)
	}
	return id, err
}

// Approve accepts a revision and queues its delivery, in one transaction: an
// approval without a delivery, or the other way round, cannot exist.
func (s *Service) Approve(ctx context.Context, sc spaces.Scope, ref string, in Approval) (Task, error) {
	if in.Changes != nil {
		in.Changes.Priority = in.Priority
		if err := in.Changes.validate(); err != nil {
			return Task{}, err
		}
	}
	return s.review(ctx, sc, ref, in.Seen, unapproved, func(tx *sqlitedb.Tx, v view) error {
		// What nobody can look at any more cannot be approved.
		attached, err := files.OfTask(ctx, tx, v.ID)
		if err != nil {
			return err
		}
		ids := []string{}
		for _, f := range attached {
			if f.State != files.Stored {
				return apperr.New(apperr.CodeConflict, "the content of “%s” was removed, so nobody can look at it; take the file out of the task before you approve", f.Name)
			}
			ids = append(ids, f.ID)
		}
		if in.Changes != nil {
			v.Mine = false // a reviewer's wording, even of their own proposal
			if err := s.edit(ctx, tx, v, sc.Actor, *in.Changes, nil); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state = 'accepted', priority = ?, approved_revision = revision, updated_at = ?, version = version + 1 WHERE id = ?`,
			in.Priority, tx.NowMillis(), v.ID); err != nil {
			return err
		}
		t, err := s.Find(ctx, tx, v.ID)
		if err != nil {
			return err
		}
		review, err := s.decide(ctx, tx, t, sc.Actor, "approved", strings.TrimSpace(in.Comment))
		if err != nil {
			return err
		}
		id, err := ulid.NewPrefixed("dlv")
		if err != nil {
			return err
		}
		p := s.payload(t, v.space, attached, false)
		if _, err := tx.ExecContext(ctx, `INSERT INTO deliveries (id, task_id, revision, review_id, connection, upstream_space, correlation_id, title, body, urgency, state,
			next_attempt_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?)`,
			id, t.ID, t.Revision, review, v.space.Connection, p.UpstreamSpace, correlation(t.ID, t.Revision), p.Title, p.Body, p.Urgency,
			tx.NowMillis(), tx.NowMillis(), tx.NowMillis()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO delivery_files (delivery_id, file_id, position, upload_key) SELECT ?, file_id, position, `+newUploadKey+` FROM task_files WHERE task_id = ?`, id, t.ID); err != nil {
			return err
		}
		tx.AfterCommit(s.Wake)
		return s.record(ctx, tx, "approved", t, sc.Actor.Name, "approved revision "+strconv.FormatInt(t.Revision, 10)+" for SpaceMan",
			map[string]any{"delivery_id": id, "priority": t.Priority, "correlation_id": correlation(t.ID, t.Revision), "files": ids})
	})
}

// MarkReady says that a proposal has all a decision needs.
func (s *Service) MarkReady(ctx context.Context, sc spaces.Scope, ref string, in Decision) (Task, error) {
	return s.review(ctx, sc, ref, in.Seen, []string{Proposed, NeedsInformation}, func(tx *sqlitedb.Tx, v view) error {
		t, err := s.set(ctx, tx, v.ID, Ready)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, "ready", t, sc.Actor.Name, "marked this ready for review", nil)
	})
}

// RequestInformation asks the requester a question.
func (s *Service) RequestInformation(ctx context.Context, sc spaces.Scope, ref string, in Decision) (Task, error) {
	question := strings.TrimSpace(in.Comment)
	if question == "" {
		return Task{}, apperr.New(apperr.CodeInvalid, "say what you need to know")
	}
	return s.review(ctx, sc, ref, in.Seen, unapproved, func(tx *sqlitedb.Tx, v view) error {
		t, err := s.set(ctx, tx, v.ID, NeedsInformation)
		if err != nil {
			return err
		}
		if _, err := s.decide(ctx, tx, t, sc.Actor, "information_requested", question); err != nil {
			return err
		}
		if err := errors.Join(s.say(ctx, tx, t, "question", sc.Actor.Name, sc.Actor.UserID, question), index(ctx, tx, t.ID)); err != nil {
			return err
		}
		return s.record(ctx, tx, "information_requested", t, sc.Actor.Name, "asked for information", nil)
	})
}

// Reject declines a proposal.
func (s *Service) Reject(ctx context.Context, sc spaces.Scope, ref string, in Decision) (Task, error) {
	return s.review(ctx, sc, ref, in.Seen, unapproved, func(tx *sqlitedb.Tx, v view) error {
		t, err := s.set(ctx, tx, v.ID, Rejected)
		if err != nil {
			return err
		}
		why := strings.TrimSpace(in.Comment)
		if _, err := s.decide(ctx, tx, t, sc.Actor, "rejected", why); err != nil {
			return err
		}
		said := "rejected this"
		if why != "" {
			said += ": " + why
		}
		return s.record(ctx, tx, "rejected", t, sc.Actor.Name, said, nil)
	})
}

// MarkDuplicate closes a proposal in favor of another task of the space.
func (s *Service) MarkDuplicate(ctx context.Context, sc spaces.Scope, ref, of string, in Decision) (Task, error) {
	return s.review(ctx, sc, ref, in.Seen, unapproved, func(tx *sqlitedb.Tx, v view) error {
		other, err := s.Find(ctx, tx, of)
		if err != nil || other.SpaceID != v.SpaceID {
			return apperr.New(apperr.CodeInvalid, "%s is not a task of this space", of)
		}
		if other.ID == v.ID || other.State == Duplicate {
			return apperr.New(apperr.CodeInvalid, "choose the original task")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET duplicate_of = ? WHERE id = ?`, other.ID, v.ID); err != nil {
			return err
		}
		t, err := s.set(ctx, tx, v.ID, Duplicate)
		if err != nil {
			return err
		}
		if _, err := s.decide(ctx, tx, t, sc.Actor, "duplicate", strings.TrimSpace(in.Comment)); err != nil {
			return err
		}
		return s.record(ctx, tx, "duplicate", t, sc.Actor.Name, "marked this as a duplicate of "+other.Key, nil)
	})
}

// Move gives an unapproved task to another space. What the old space's people
// said stays there, and the new space reviews it from the beginning.
func (s *Service) Move(ctx context.Context, sc, to spaces.Scope, ref string, in Decision) (Task, error) {
	return s.review(ctx, sc, ref, in.Seen, unapproved, func(tx *sqlitedb.Tx, v view) error {
		target, acc, err := to.Look(ctx, tx)
		if err != nil {
			return err
		}
		if !acc.Review {
			return apperr.New(apperr.CodeForbidden, "you must be a reviewer of the other space too")
		}
		if target.ID == v.SpaceID {
			return apperr.New(apperr.CodeInvalid, "the task is in this space already")
		}
		if _, err := s.decide(ctx, tx, v.Task, sc.Actor, "moved", strings.TrimSpace(in.Comment)); err != nil {
			return err
		}
		if err := s.say(ctx, tx, v.Task, "activity", sc.Actor.Name, "", "moved this to another space"); err != nil {
			return err
		}
		if err := number(ctx, tx, target, v.ID, func(n int64, key string) error {
			_, err := tx.ExecContext(ctx, `UPDATE tasks SET space_id = ?, number = ?, task_key = ?, state = 'proposed', revision = revision + 1, reviewer_id = NULL, conversation_id = NULL,
				source_url = '', source_message = '', updated_at = ?, version = version + 1 WHERE id = ?`, target.ID, n, key, tx.NowMillis(), v.ID)
			return err
		}); err != nil {
			return err
		}
		if err := errors.Join(revise(ctx, tx, v.ID, sc.Actor.Name), index(ctx, tx, v.ID)); err != nil {
			return err
		}
		t, err := s.Find(ctx, tx, v.ID)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, "moved", t, sc.Actor.Name, "moved this here", map[string]any{"from": v.SpaceSlug, "from_key": v.Key})
	})
}

// Archive puts a closed task away, and Reopen brings one back that was never
// approved.
func (s *Service) Archive(ctx context.Context, sc spaces.Scope, ref string, in Decision) (Task, error) {
	return s.review(ctx, sc, ref, in.Seen, []string{Done, Rejected, Duplicate, Withdrawn}, func(tx *sqlitedb.Tx, v view) error {
		t, err := s.set(ctx, tx, v.ID, Archived)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, "archived", t, sc.Actor.Name, "archived this", nil)
	})
}

// Reopen puts a closed task that was never approved back in front of the
// reviewers.
func (s *Service) Reopen(ctx context.Context, sc spaces.Scope, ref string, in Decision) (Task, error) {
	return s.review(ctx, sc, ref, in.Seen, []string{Rejected, Duplicate, Withdrawn, Archived}, func(tx *sqlitedb.Tx, v view) error {
		if v.ApprovedRevision > 0 {
			return apperr.New(apperr.CodeConflict, "%s was approved once; propose a new task instead", v.Key)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET duplicate_of = NULL WHERE id = ?`, v.ID); err != nil {
			return err
		}
		t, err := s.set(ctx, tx, v.ID, Proposed)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, "reopened", t, sc.Actor.Name, "reopened this", nil)
	})
}
