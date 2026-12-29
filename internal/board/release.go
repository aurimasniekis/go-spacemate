package board

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Place is where a task was asked for, and where its requester hears about it.
type Place struct {
	ID     string `json:"id" doc:"Names this place; send it back with what is to be posted there. Empty: nowhere"`
	Where  string `json:"where" doc:"In words, with who can read it; empty: nowhere"`
	Reason string `json:"reason" doc:"Why nothing can be posted there"`
}

// Places knows where tasks were asked for. The chat does.
type Places interface {
	Place(ctx context.Context, q settings.Querier, t Task) (Place, error)
	// Post says something there. Key makes it happen once. done is false when it
	// is only on its way: then Posted hears how it went.
	Post(ctx context.Context, tx *sqlitedb.Tx, t Task, key, markdown string) (done bool, err error)
}

// PostTo sets where releases go. Call it before use.
func (s *Service) PostTo(p Places) { s.places = p }

// States of a release.
const (
	Waiting   = "waiting"
	Posted    = "posted"
	Unclear   = "unclear"
	Failed    = "failed"
	NotPosted = "not_posted"
)

// maxRelease is the length of a release. Slack and Telegram take more.
const maxRelease = 10_000

// Result is what the agents wrote at the end of a task.
type Result struct {
	Text           string    `json:"text"`
	SecretsRemoved bool      `json:"secrets_removed" doc:"Something that looked like a credential was taken out"`
	ReceivedAt     time.Time `json:"received_at"`
}

// Release is what a reviewer let the requester know.
type Release struct {
	ID         string    `json:"id"`
	Text       string    `json:"text"`
	ReleasedBy string    `json:"released_by"`
	CreatedAt  time.Time `json:"created_at"`
	State      string    `json:"state" doc:"For reviewers. waiting: on its way; posted; unclear: it may have been posted; failed, not_posted: it was not"`
	CanPost    bool      `json:"can_post" doc:"For reviewers: there is a conversation that it could be posted to again"`
	Reason     string    `json:"reason" doc:"For reviewers: why it was not posted"`
}

// ReleaseInput is what a reviewer lets the requester know.
type ReleaseInput struct {
	Text string `json:"text" minLength:"1" maxLength:"10000" doc:"Markdown. Credentials are taken out."`
	// After makes a release happen once, however often it is sent.
	After int    `json:"after" minimum:"0" doc:"How many releases the task had when you wrote this"`
	Place string `json:"place" doc:"The id of the place you were shown. Empty: you were shown that it is not posted anywhere"`
}

// ReleaseDecision is what a reviewer does about a release that was not posted.
type ReleaseDecision struct {
	Action string `json:"action" enum:"posted,post_again" doc:"posted: it is there; post_again: it is not, post it"`
	Place  string `json:"place" required:"false" doc:"With post_again: the id of the place you were shown"`
}

// keepResult stores the result of a task and reports whether it is new.
func keepResult(ctx context.Context, tx *sqlitedb.Tx, taskID, text string) (bool, error) {
	if text = strings.TrimSpace(text); text == "" {
		return false, nil
	}
	clean := secret.RemoveString(text)
	return store.Changed(ctx, tx, `INSERT INTO task_results (task_id, body, secrets_removed, received_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (task_id) DO UPDATE SET body = excluded.body, secrets_removed = excluded.secrets_removed, received_at = excluded.received_at WHERE body <> excluded.body`,
		taskID, clean, clean != text, tx.NowMillis())
}

// result returns the result of a task, or nil. Only a reviewer may see it.
func result(ctx context.Context, q querier, taskID string) (*Result, error) {
	var r Result
	var at int64
	err := q.QueryRowContext(ctx, `SELECT body, secrets_removed, received_at FROM task_results WHERE task_id = ?`, taskID).Scan(&r.Text, &r.SecretsRemoved, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // there is none
	}
	r.ReceivedAt = sqlitedb.FromMillis(at)
	return &r, err
}

// releaseState is the state of a release. One whose message is gone, because its
// conversation was deleted, is not on its way any more.
const releaseState = `CASE WHEN state = 'waiting' AND NOT EXISTS (SELECT 1 FROM outgoing_messages o WHERE o.dedupe_key = 'release:' || task_releases.id || ':' || posts) THEN 'failed' ELSE state END`

func releases(ctx context.Context, q querier, taskID string, reviewer bool) ([]Release, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, body, released_name, created_at, `+releaseState+`, reason,
		EXISTS (SELECT 1 FROM tasks t JOIN conversations c ON c.id = t.conversation_id WHERE t.id = task_releases.task_id)
		FROM task_releases WHERE task_id = ? ORDER BY number`, taskID)
	return store.Collect(rows, err, func(r *sql.Rows) (x Release, err error) {
		var at int64
		err = r.Scan(&x.ID, &x.Text, &x.ReleasedBy, &at, &x.State, &x.Reason, &x.CanPost)
		x.CreatedAt = sqlitedb.FromMillis(at)
		if !reviewer {
			x.State, x.Reason, x.CanPost = "", "", false
		}
		return x, err
	})
}

// reviewer refuses everybody but a reviewer with a session of the web
// application: no token, chat or model gets past it.
func (v view) reviewer(sc spaces.Scope) error {
	if !v.acc.Review || sc.Actor.UserID == "" || sc.Actor.TokenID != "" {
		return errReviewer
	}
	return nil
}

// ReleasePlace says where a release would be posted.
func (s *Service) ReleasePlace(ctx context.Context, sc spaces.Scope, ref string) (Place, error) {
	v, err := s.open(ctx, s.st.Read(), sc, ref)
	if err == nil {
		err = v.reviewer(sc)
	}
	if err != nil {
		return Place{}, err
	}
	return s.places.Place(ctx, s.st.Read(), v.Task)
}

// Release lets the requester know what came of a task: on the task, and where
// they asked for it.
func (s *Service) Release(ctx context.Context, sc spaces.Scope, ref string, in ReleaseInput) (Task, error) {
	text := strings.TrimSpace(secret.RemoveString(in.Text))
	if text == "" || utf8.RuneCountInString(text) > maxRelease {
		return Task{}, apperr.New(apperr.CodeInvalid, "a release must be 1 to %d characters", maxRelease)
	}
	return s.change(ctx, sc, "task.release", ref, func(tx *sqlitedb.Tx, v view) error {
		if err := v.reviewer(sc); err != nil {
			return err
		}
		if r, err := result(ctx, tx, v.ID); err != nil {
			return err
		} else if r == nil || !slices.Contains([]string{InSpaceMan, Done, Archived}, v.State) {
			return apperr.New(apperr.CodeConflict, "SpaceMan has no result of %s yet", v.Key)
		}
		var had int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM task_releases WHERE task_id = ?`, v.ID).Scan(&had); err != nil {
			return err
		}
		if had != in.After {
			return apperr.New(apperr.CodeConflict, "something was released since you opened this; look at the task before you release more")
		}
		to, err := s.shown(ctx, tx, v.Task, in.Place)
		if err != nil {
			return err
		}
		id, err := ulid.NewPrefixed("rel")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_releases (id, task_id, number, body, released_by, released_name, state, created_at) VALUES (?, ?, ?, ?, ?, ?, 'waiting', ?)`,
			id, v.ID, had+1, text, sc.Actor.UserID, sc.Actor.Name, tx.NowMillis()); err != nil {
			return err
		}
		state, err := s.post(ctx, tx, v.Task, to, id, text, 1)
		if err != nil {
			return err
		}
		t, err := s.set(ctx, tx, v.ID, v.State)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, "released", t, sc.Actor.Name, "told the requester what came of this",
			map[string]any{"release_id": id, "length": utf8.RuneCountInString(text), "posting": state})
	})
}

// shown returns where a release of a task goes now, if that is the place its
// reviewer was shown: nothing is posted where nobody saw that it would be.
func (s *Service) shown(ctx context.Context, q settings.Querier, t Task, place string) (Place, error) {
	to, err := s.places.Place(ctx, q, t)
	if err != nil || to.ID == place {
		return to, err
	}
	now := to.Where
	if to.Reason != "" {
		now = "Nowhere. " + to.Reason
	}
	return to, apperr.New(apperr.CodeConflict, "where this would be posted has changed. Now: %s Look, and release again if that is right", now)
}

// MayPost says why the posting with a key of Post must not be sent any more:
// where it goes has changed, or is not allowed, since the reviewer saw it.
// Empty: send it. To be asked directly before sending.
func (s *Service) MayPost(ctx context.Context, q querier, key string) (reason string, err error) {
	id, nth, _ := strings.Cut(strings.TrimPrefix(key, "release:"), ":")
	var taskID, place string
	err = q.QueryRowContext(ctx, `SELECT task_id, place FROM task_releases WHERE id = ? AND posts = ?`, id, nth).Scan(&taskID, &place)
	if errors.Is(err, sql.ErrNoRows) {
		return "The release is not there any more.", nil
	}
	if err != nil {
		return "", err
	}
	t, err := s.Find(ctx, q, taskID)
	if err != nil {
		return "", err
	}
	to, err := s.places.Place(ctx, q, t)
	switch {
	case err != nil || to.Reason != "":
		return to.Reason, err
	case to.ID != place:
		return "Where it would be posted has changed since it was released.", nil
	}
	return "", nil
}

// post posts a release for the nth time, when there is a place for it.
func (s *Service) post(ctx context.Context, tx *sqlitedb.Tx, t Task, to Place, id, text string, nth int) (state string, err error) {
	state = NotPosted
	if to.Reason == "" {
		done, err := s.places.Post(ctx, tx, t, "release:"+id+":"+strconv.Itoa(nth), text)
		if err != nil {
			return "", err
		}
		if state = Waiting; done {
			state = Posted
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE task_releases SET state = ?, reason = ?, posts = ?, place = ? WHERE id = ?`, state, to.Reason, nth, to.ID, id)
	return state, err
}

// Posted says how the posting with a key of Post went.
func (s *Service) Posted(ctx context.Context, tx *sqlitedb.Tx, key, state, reason string) error {
	id, nth, _ := strings.Cut(strings.TrimPrefix(key, "release:"), ":")
	var taskID string
	err := tx.QueryRowContext(ctx, `UPDATE task_releases SET state = ?, reason = ? WHERE id = ? AND posts = ? RETURNING task_id`, state, reason, id, nth).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if state == Waiting || state == Posted {
		return s.st.Notify(ctx, tx, store.Change{Kind: "task", Action: "update", ID: taskID})
	}
	t, err := s.Find(ctx, tx, taskID)
	if err != nil {
		return err
	}
	said := "is not certain that the requester was told; a reviewer must look at it"
	if state == NotPosted {
		said = "did not post what came of this; a reviewer must look at it"
	}
	return s.record(ctx, tx, "release_failed", t, "SpaceMate", said, map[string]any{"release_id": id, "posting": state})
}

// ResolveRelease continues a release that was not posted, or may not have been.
func (s *Service) ResolveRelease(ctx context.Context, sc spaces.Scope, ref, id string, in ReleaseDecision) (Task, error) {
	return s.change(ctx, sc, "release.resolve", ref, func(tx *sqlitedb.Tx, v view) error {
		if err := v.reviewer(sc); err != nil {
			return err
		}
		var state, text string
		var posts int
		err := tx.QueryRowContext(ctx, `SELECT `+releaseState+`, body, posts FROM task_releases WHERE id = ? AND task_id = ?`, id, v.ID).Scan(&state, &text, &posts)
		if errors.Is(err, sql.ErrNoRows) {
			return apperr.New(apperr.CodeNotFound, "no such release")
		}
		if err != nil {
			return err
		}
		var said string
		switch {
		case in.Action == "posted" && state == Unclear:
			said = "saw that the requester was told"
			_, err = tx.ExecContext(ctx, `UPDATE task_releases SET state = 'posted', reason = '' WHERE id = ?`, id)
		case in.Action == "post_again" && (state == Unclear || state == Failed || state == NotPosted):
			said = "asked to tell the requester again"
			var to Place
			if to, err = s.shown(ctx, tx, v.Task, in.Place); err == nil {
				state, err = s.post(ctx, tx, v.Task, to, id, text, posts+1)
			}
		default:
			return apperr.New(apperr.CodeConflict, "there is nothing to decide about this release")
		}
		if err != nil {
			return err
		}
		t, err := s.set(ctx, tx, v.ID, v.State)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, "release_"+in.Action, t, sc.Actor.Name, said, map[string]any{"release_id": id, "posting": state})
	})
}
