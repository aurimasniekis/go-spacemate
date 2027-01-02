package board

// Files of a release. The text and every file have a state of their own, because
// a platform can take one and refuse the other. What may have been posted is
// never posted again by itself: see Interrupted.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Withheld is the state of a released file that was taken back before it was
// sent.
const Withheld = "withheld"

const (
	// ShareKey is how the key of a release with files starts. Another worker
	// sends those, so that a slow upload holds up no message.
	ShareKey = "share:"
	// ReleaseKey is how the key of a release without files starts.
	ReleaseKey = "release:"
	// aboutFiles ends the key of the line that says which files are missing.
	aboutFiles = ":files"
	// askFor is how long a release waits for SpaceMan.
	askFor = 10 * time.Second
)

// ReleasedFile is a file that a reviewer let the requester have.
type ReleasedFile struct {
	File   files.File `json:"file"`
	State  string     `json:"state" doc:"For reviewers. waiting: on its way; posted; unclear: it may have been posted; failed: it was not; withheld: taken back in SpaceMan before it was sent, and shown to nobody else; not_posted: the release is not posted anywhere"`
	Reason string     `json:"reason" doc:"For reviewers: why it was not posted"`
}

// ChosenFile is a file that a reviewer releases, as they saw it.
type ChosenFile struct {
	ID     string `json:"id" doc:"The id of the file in handed_files"`
	SHA256 string `json:"sha256" pattern:"^[0-9a-f]{64}$" doc:"Its sha256 there"`
}

// ReleasableFile is a file that could go with a release.
type ReleasableFile struct {
	ID     string `json:"id"`
	Reason string `json:"reason" doc:"Why it cannot go where the text goes; empty: it can, as far as SpaceMate knows"`
}

// ReleasePreview is where a release would be posted, and what could go with it.
type ReleasePreview struct {
	Place
	Files []ReleasableFile `json:"files" doc:"Of handed_files, those that are here"`
}

// What is wrong with a chosen file, as the message of the field "body.files[i]"
// says it.
const (
	FileTakenBack  = "taken_back"      // not handed over any more, or another one
	FileUnchecked  = "not_checked"     // SpaceMan could not be asked
	FileNotAllowed = "not_taken_there" // where the text goes does not take it
)

func postingKey(id string, nth int, files bool) string {
	start := ReleaseKey
	if files {
		start = ShareKey
	}
	return start + id + ":" + strconv.Itoa(nth)
}

// posting is the release a key is of, and the how manieth time it is posted.
func posting(key string) (id, nth string) {
	key = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(key, ShareKey), ReleaseKey), aboutFiles)
	id, nth, _ = strings.Cut(key, ":")
	return id, nth
}

// MissingKey is the key of the line that says in the thread that files of a
// posting are missing. It is sent at most once.
func MissingKey(key string) string {
	id, nth := posting(key)
	return ReleaseKey + id + ":" + nth + aboutFiles
}

// fileState is the state of a released file. One that is on its way is not any
// more when its conversation was deleted; what was being sent then may be there.
const fileState = `CASE WHEN x.state NOT IN ('waiting', 'sending') THEN x.state
	WHEN EXISTS (SELECT 1 FROM outgoing_messages o JOIN task_releases l ON o.dedupe_key = 'share:' || l.id || ':' || l.posts WHERE l.id = x.release_id) THEN 'waiting' WHEN x.state = 'sending' THEN 'unclear' ELSE 'failed' END`

func released(ctx context.Context, q querier, releaseID string, reviewer bool) ([]ReleasedFile, error) {
	rows, err := q.QueryContext(ctx, `SELECT x.file_id, `+fileState+`, x.reason FROM task_release_files x WHERE x.release_id = ? AND (? OR x.state <> 'withheld') ORDER BY x.position`, releaseID, reviewer)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (f ReleasedFile, err error) {
		err = r.Scan(&f.File.ID, &f.State, &f.Reason)
		return f, err
	})
	for i := range list {
		if err != nil {
			break
		}
		if (list[i].State == Failed || list[i].State == Unclear) && list[i].Reason == "" {
			list[i].Reason = "Its conversation was deleted before SpaceMate knew that it arrived."
		}
		list[i].File, err = files.Get(ctx, q, list[i].File.ID)
		if !reviewer {
			list[i].State, list[i].Reason = "", ""
		}
	}
	return list, err
}

func scanText(r *sql.Rows) (s string, err error) { err = r.Scan(&s); return s, err }

func waitingFiles(ctx context.Context, q querier, releaseID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT file_id FROM task_release_files WHERE release_id = ? AND state = 'waiting' ORDER BY position`, releaseID)
	return store.Collect(rows, err, scanText)
}

func fileStates(ctx context.Context, q querier, releaseID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+fileState+` FROM task_release_files x WHERE x.release_id = ?`, releaseID)
	return store.Collect(rows, err, scanText)
}

// pick is a chosen file that is here and still handed over.
type pick struct {
	file               files.File
	attachment, sha256 string // in SpaceMan
}

func ids(list []pick) []string {
	out := []string{}
	for _, p := range list {
		out = append(out, p.file.ID)
	}
	return out
}

// wrongFile refuses a release because of the chosen files at these places.
func wrongFile(code apperr.Code, reason, text string, at ...int) error {
	e := apperr.New(code, "%s", text)
	for _, i := range at {
		e.Fields = append(e.Fields, apperr.FieldError{Field: fmt.Sprintf("body.files[%d]", i), Message: reason})
	}
	return e
}

func quoted(list []pick, at []int) string {
	names := []string{}
	for _, i := range at {
		names = append(names, "“"+list[i].file.Name+"”")
	}
	return strings.Join(names, ", ")
}

// chosen looks up the files a reviewer chose: each is handed over for this task,
// here, and what the reviewer saw.
func chosen(ctx context.Context, q querier, taskID string, in []ChosenFile) ([]pick, error) {
	out, seen := []pick{}, map[string]bool{}
	for i, c := range in {
		if seen[c.ID] {
			return nil, wrongFile(apperr.CodeInvalid, "twice", "a file is there twice", i)
		}
		seen[c.ID] = true
		p := pick{}
		var gone bool
		err := q.QueryRowContext(ctx, `SELECT attachment_id, sha256, gone_at IS NOT NULL FROM task_handovers WHERE task_id = ? AND file_id = ? ORDER BY gone_at IS NOT NULL LIMIT 1`, taskID, c.ID).Scan(&p.attachment, &p.sha256, &gone)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, wrongFile(apperr.CodeConflict, FileTakenBack, "a file you chose is not handed over any more; look at the files again, or release without it", i)
		}
		if err == nil {
			p.file, err = files.Get(ctx, q, c.ID)
		}
		switch {
		case err != nil:
			return nil, err
		case gone:
			return nil, wrongFile(apperr.CodeConflict, FileTakenBack, "“"+p.file.Name+"” was taken back in SpaceMan. Release without it", i)
		case p.file.State != files.Stored:
			return nil, wrongFile(apperr.CodeConflict, files.FileGone, "the content of “"+p.file.Name+"” was removed here. Release without it", i)
		case p.file.SHA256 != c.SHA256:
			return nil, wrongFile(apperr.CodeConflict, FileTakenBack, "“"+p.file.Name+"” is not the file you looked at. Look at it again", i)
		}
		out = append(out, p)
	}
	return out, nil
}

// stillHanded asks SpaceMan whether the chosen files are still handed over. What
// is known here may be a minute old, and what was sent cannot be taken back.
func (s *Service) stillHanded(ctx context.Context, sc spaces.Scope, ref string, in ReleaseInput) error {
	q := s.st.Read()
	v, err := s.open(ctx, q, sc, ref)
	if err == nil {
		err = v.reviewer(sc)
	}
	if err == nil {
		err = after(ctx, q, v.ID, in.After)
	}
	if err != nil {
		return err
	}
	list, err := chosen(ctx, q, v.ID, in.Files)
	if err != nil {
		return err
	}
	var all []int
	for i := range list {
		all = append(all, i)
	}
	unsure := func(why string) error {
		return wrongFile(apperr.CodeUnavailable, FileUnchecked, "nothing was released: "+why+", so SpaceMate cannot know whether "+quoted(list, all)+" may still be sent. Try again, or release without files", all...)
	}
	var space, itemID string
	err = q.QueryRowContext(ctx, `SELECT upstream_space, inbox_item_id FROM deliveries WHERE task_id = ? AND revision = ? AND state = 'delivered'`, v.ID, v.ApprovedRevision).Scan(&space, &itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return unsure("SpaceMan does not have this task")
	}
	if err != nil {
		return err
	}
	c, err := s.spaces.SpaceMan(ctx, spaces.ForInbox)
	if err != nil {
		return unsure("SpaceMan is not set up")
	}
	ask, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()
	item, err := c.InboxItem(ask, space, itemID)
	if err != nil {
		if status := spaceman.Status(err); status != 0 {
			return unsure(fmt.Sprintf("SpaceMan answered %d", status))
		}
		return unsure("SpaceMan did not answer")
	}
	if item.ID != itemID {
		return unsure("SpaceMan does not say which item it answered about")
	}
	// Trying again does not help: somebody there has to link it again.
	if item.LinkedKind != "task" || item.LinkedID == "" {
		return wrongFile(apperr.CodeUnavailable, FileUnchecked, "nothing was released: SpaceMan no longer links this item to a task, so "+quoted(list, all)+" cannot be sent. The text can be released without files", all...)
	}
	if item.RequesterFiles.Unreadable {
		return unsure("SpaceMan's list of files cannot be read")
	}
	now := map[string]string{}
	for _, f := range item.RequesterFiles.Files {
		now[f.AttachmentID] = f.SHA256
	}
	var missing []int
	for i, p := range list {
		if now[p.attachment] != p.sha256 {
			missing = append(missing, i)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	// Then the task shows it too, and not a minute later.
	if err := s.listed(ask, newLook(ask, c), v.ID, itemID, item); err != nil {
		s.log.Warn("the files of a task were not brought up to date", "task", v.ID, "error", err)
	}
	return wrongFile(apperr.CodeConflict, FileTakenBack, "nothing was released: SpaceMan does not hand over "+quoted(list, missing)+" any more. Release without it", missing...)
}

// releasable says of the files handed over for a task whether they can go to a
// place.
func (s *Service) releasable(ctx context.Context, q querier, t Task, to Place) ([]ReleasableFile, error) {
	list, err := handed(ctx, q, t.ID)
	if err != nil {
		return nil, err
	}
	here, out := []files.File{}, []ReleasableFile{}
	for _, h := range list {
		if h.File != nil && h.File.State == files.Stored {
			here, out = append(here, *h.File), append(out, ReleasableFile{ID: h.File.ID})
		}
	}
	if to.Reason != "" || len(here) == 0 {
		return out, nil
	}
	why, err := s.places.Takes(ctx, q, t, here)
	for i := range why {
		out[i].Reason = why[i]
	}
	return out, err
}

// fits refuses files that certainly cannot go where the text goes: the reviewer
// chooses whether it goes without them.
func (s *Service) fits(ctx context.Context, q querier, t Task, to Place, list []pick) error {
	if to.Reason != "" || len(list) == 0 {
		return nil
	}
	all := []files.File{}
	for _, p := range list {
		all = append(all, p.file)
	}
	why, err := s.places.Takes(ctx, q, t, all)
	if err != nil {
		return err
	}
	var at []int
	text := ""
	for i, w := range why {
		if w != "" {
			at = append(at, i)
			text += " “" + list[i].file.Name + "”: " + w
		}
	}
	if len(at) == 0 {
		return nil
	}
	return wrongFile(apperr.CodeConflict, FileNotAllowed, "nothing was released, because a file cannot go where the text goes."+text+" Release without it", at...)
}

// postAgain posts what is not there of a release. A file that cannot go there
// does not keep the rest from it.
func (s *Service) postAgain(ctx context.Context, tx *sqlitedb.Tx, t Task, to Place, id, text string, nth int, said bool) (string, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE task_release_files SET state = 'waiting', reason = '', alone = 0, attempts = 0, external_id = '' WHERE release_id = ? AND state NOT IN ('posted', 'withheld')`, id); err != nil {
		return "", err
	}
	with, err := waitingFiles(ctx, tx, id)
	if err != nil {
		return "", err
	}
	if to.Reason == "" && len(with) > 0 {
		list := []files.File{}
		for _, f := range with {
			x, err := files.Get(ctx, tx, f)
			if err != nil {
				return "", err
			}
			list = append(list, x)
		}
		why, err := s.places.Takes(ctx, tx, t, list)
		if err != nil {
			return "", err
		}
		left := len(with)
		for i, w := range why {
			if w == "" {
				continue
			}
			left--
			if _, err := tx.ExecContext(ctx, `UPDATE task_release_files SET state = 'failed', reason = ? WHERE release_id = ? AND file_id = ?`, w, id, with[i]); err != nil {
				return "", err
			}
		}
		if left == 0 && said {
			return "", apperr.New(apperr.CodeConflict, "the files still cannot go there. %s", why[0])
		}
	}
	return s.post(ctx, tx, t, to, id, text, nth, said)
}

// ToShare is what is left to post of a release with files.
type ToShare struct {
	Said  bool // the text is there
	Files []SharedFile
}

// SharedFile is a released file that is still to be posted.
type SharedFile struct {
	files.File
	// Uploaded is the platform's ID of an upload that is not shown yet.
	Uploaded string
	// Alone: it was refused together with something else.
	Alone    bool
	Attempts int
}

// ToShare returns what is left of a posting. A file that was taken back before
// it was sent, or whose content is gone, is not sent any more.
func (s *Service) ToShare(ctx context.Context, tx *sqlitedb.Tx, key string) (left ToShare, err error) {
	id, _ := posting(key)
	if _, err := tx.ExecContext(ctx, `UPDATE task_release_files SET state = 'withheld', reason = 'It was taken back in SpaceMan before it was sent.' WHERE release_id = ?1 AND state = 'waiting'
		AND NOT EXISTS (SELECT 1 FROM task_handovers h JOIN task_releases l ON l.task_id = h.task_id WHERE l.id = ?1 AND h.file_id = task_release_files.file_id AND h.gone_at IS NULL)`, id); err != nil {
		return left, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task_release_files SET state = 'failed', reason = 'Its content was removed here.' WHERE release_id = ? AND state = 'waiting'
		AND NOT EXISTS (SELECT 1 FROM files f WHERE f.id = file_id AND f.state = 'stored' AND f.sha256 = task_release_files.sha256)`, id); err != nil {
		return left, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT state = 'posted' FROM task_releases WHERE id = ?`, id).Scan(&left.Said); err != nil {
		return left, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT file_id, external_id, alone, attempts FROM task_release_files WHERE release_id = ? AND state = 'waiting' ORDER BY position`, id)
	left.Files, err = store.Collect(rows, err, func(r *sql.Rows) (f SharedFile, err error) {
		err = r.Scan(&f.ID, &f.Uploaded, &f.Alone, &f.Attempts)
		return f, err
	})
	for i := range left.Files {
		if err == nil {
			left.Files[i].File, err = files.Get(ctx, tx, left.Files[i].ID)
		}
	}
	return left, err
}

// A FileChange is what happened to files of a posting.
type FileChange struct {
	State, Reason string
	// External is what the platform calls it; empty: nothing.
	External string
	// Alone makes each go by itself from now on.
	Alone bool
	// Tried counts as one try.
	Tried bool
}

// Share stores what happened to files of a posting.
func (s *Service) Share(ctx context.Context, tx *sqlitedb.Tx, key string, fileIDs []string, c FileChange) error {
	id, _ := posting(key)
	for _, f := range fileIDs {
		if _, err := tx.ExecContext(ctx, `UPDATE task_release_files SET state = ?, reason = ?, external_id = ?, attempts = CASE WHEN ? AND NOT alone THEN 0 ELSE attempts + ? END, alone = max(alone, ?) WHERE release_id = ? AND file_id = ?`,
			c.State, c.Reason, c.External, c.Alone, c.Tried, c.Alone, id, f); err != nil {
			return err
		}
	}
	return s.updated(ctx, tx, id)
}

func (s *Service) updated(ctx context.Context, tx *sqlitedb.Tx, releaseID string) error {
	var taskID string
	if err := tx.QueryRowContext(ctx, `SELECT task_id FROM task_releases WHERE id = ?`, releaseID).Scan(&taskID); err != nil {
		return err
	}
	return s.st.Notify(ctx, tx, store.Change{Kind: "task", Action: "update", ID: taskID})
}

// Interrupted is for a posting whose request was being made when the server
// stopped. What was in it may be there. It reports whether the rest can go on:
// not when that is the text, which comes before the files.
func (s *Service) Interrupted(ctx context.Context, tx *sqlitedb.Tx, key string) (goOn bool, err error) {
	const why = "The server stopped while it was posting this."
	id, _ := posting(key)
	if _, err := tx.ExecContext(ctx, `UPDATE task_release_files SET state = 'unclear', reason = ? WHERE release_id = ? AND state = 'sending'`, why, id); err != nil {
		return false, err
	}
	var said bool
	if err := tx.QueryRowContext(ctx, `SELECT state = 'posted' FROM task_releases WHERE id = ?`, id).Scan(&said); err != nil || said {
		return said, err
	}
	return false, s.NotShared(ctx, tx, key, Unclear, why)
}

// NotShared ends a posting: the text, unless it is there, has this state, and
// what waits is not posted.
func (s *Service) NotShared(ctx context.Context, tx *sqlitedb.Tx, key, state, reason string) error {
	id, _ := posting(key)
	rest, why := state, reason
	if state == Unclear {
		rest, why = Failed, "It was not sent, because nobody knows whether the text arrived."
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task_release_files SET state = ?, reason = ? WHERE release_id = ? AND state = 'waiting'`, rest, why, id); err != nil {
		return err
	}
	var said bool
	if err := tx.QueryRowContext(ctx, `SELECT state = 'posted' FROM task_releases WHERE id = ?`, id).Scan(&said); err != nil {
		return err
	}
	if !said {
		return s.Posted(ctx, tx, key, state, reason)
	}
	return s.Shared(ctx, tx, key)
}

// Missing says how many files of a posting could not be posted. One that was
// taken back is not counted: only reviewers hear of it.
func (s *Service) Missing(ctx context.Context, q querier, key string) (n int, err error) {
	id, _ := posting(key)
	err = q.QueryRowContext(ctx, `SELECT count(*) FROM task_release_files WHERE release_id = ? AND state IN ('failed', 'not_posted')`, id).Scan(&n)
	return n, err
}

// AboutMissing is the start and the end of the keys of the lines about missing
// files of a release, whichever posting they are of.
func AboutMissing(key string) (start, end string) {
	id, _ := posting(key)
	return ReleaseKey + id + ":", aboutFiles
}

// Shared ends a posting whose text is there. When a file is not, the managers
// hear of it.
func (s *Service) Shared(ctx context.Context, tx *sqlitedb.Tx, key string) error {
	id, _ := posting(key)
	var taskID string
	var missing, unclear, withheld int
	if err := tx.QueryRowContext(ctx, `SELECT l.task_id, count(*) FILTER (WHERE x.state IN ('failed', 'not_posted')), count(*) FILTER (WHERE x.state = 'unclear'), count(*) FILTER (WHERE x.state = 'withheld')
		FROM task_releases l JOIN task_release_files x ON x.release_id = l.id WHERE l.id = ? GROUP BY l.id`, id).Scan(&taskID, &missing, &unclear, &withheld); err != nil {
		return err
	}
	if missing+unclear+withheld == 0 {
		return s.updated(ctx, tx, id)
	}
	t, err := s.Find(ctx, tx, taskID)
	if err != nil {
		return err
	}
	// The history is read by everybody who sees the task, and only reviewers may
	// notice a file that was withheld. Managers are told either way.
	said := "could not post every file of what came of this; a reviewer can look at it"
	if missing+unclear == 0 {
		said = ""
	}
	return s.record(ctx, tx, "release_incomplete", t, "SpaceMate", said,
		map[string]any{"release_id": id, "not_posted": missing + withheld, "unclear": unclear})
}
