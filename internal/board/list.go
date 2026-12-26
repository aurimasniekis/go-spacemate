package board

import (
	"context"
	"database/sql"
	"regexp"
	"strconv"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/humakit"

	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Query selects tasks.
type Query struct {
	Search    string
	States    []string
	Type      string
	Priority  string
	Label     string
	Mine      bool
	Requester string
	// Sort is updated_at, created_at or priority, with a dash for descending.
	Sort string
}

//nolint:gochecknoglobals // read-only table
var sorts = map[string]string{
	"updated_at": "t.updated_at", "created_at": "t.created_at",
	"priority": "CASE t.priority WHEN 'low' THEN 0 WHEN 'normal' THEN 1 WHEN 'high' THEN 2 ELSE 3 END",
}

var keyRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,9}-[0-9]+$`)

// terms turns what somebody typed into a query of the full-text index. Every
// word is quoted, so nothing in it is an operator.
func terms(text, join string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	out := []string{}
	for _, w := range words[:min(len(words), 24)] {
		out = append(out, `"`+w+`"*`)
	}
	return strings.Join(out, join)
}

// List returns a page of the tasks the scopes may see, one scope for each
// space.
func (s *Service) List(ctx context.Context, in []spaces.Scope, q Query, page humakit.PageParams) (humakit.Page[Task], error) {
	none := humakit.Page[Task]{Items: []Task{}}
	where, args := []string{}, []any{}
	add := func(cond string, a ...any) { where, args = append(where, cond), append(args, a...) }
	var reach []string
	for _, sc := range in {
		_, acc, err := sc.Look(ctx, s.st.Read())
		if err != nil {
			return none, err
		}
		switch {
		case acc.Read:
			reach, args = append(reach, `t.space_id = ?`), append(args, sc.SpaceID)
		case acc.Own:
			reach, args = append(reach, `(t.space_id = ? AND (t.requester_user = ? OR t.requester_identity = ?))`), append(args, sc.SpaceID, nullable(sc.Actor.UserID), nullable(sc.Actor.IdentityID))
		}
	}
	if len(reach) == 0 {
		return none, nil
	}
	where = append(where, "("+strings.Join(reach, " OR ")+")")
	switch t := terms(q.Search, " "); {
	case keyRE.MatchString(strings.TrimSpace(q.Search)):
		add(`t.id = (SELECT task_id FROM task_keys WHERE task_key = upper(?))`, strings.TrimSpace(q.Search))
	case t != "":
		add(`t.seq IN (SELECT rowid FROM task_search WHERE task_search MATCH ?)`, t)
	case strings.TrimSpace(q.Search) != "":
		add(`0`) // only punctuation
	}
	if len(q.States) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(q.States)), ",")
		a := []any{}
		for _, st := range q.States {
			a = append(a, st)
		}
		add(`t.state IN (`+marks+`)`, a...)
	}
	if q.Type != "" {
		add(`t.type = ?`, q.Type)
	}
	if q.Priority != "" {
		add(`t.priority = ?`, q.Priority)
	}
	if q.Label != "" {
		add(`EXISTS (SELECT 1 FROM json_each(t.labels) WHERE value = ?)`, q.Label)
	}
	if q.Requester != "" {
		add(`t.requester_name = ? COLLATE NOCASE`, q.Requester)
	}
	if q.Mine {
		add(`(t.requester_user = ? OR t.requester_identity = ?)`, nullable(in[0].Actor.UserID), nullable(in[0].Actor.IdentityID))
	}
	if q.Sort == "" {
		q.Sort = "-updated_at"
	}
	field, desc := strings.CutPrefix(q.Sort, "-")
	column, ok := sorts[field]
	if !ok {
		return none, apperr.New(apperr.CodeInvalid, "cannot sort by %q", q.Sort)
	}
	order, compare := " ASC", " > "
	if desc {
		order, compare = " DESC", " < "
	}
	key, id, err := page.After()
	if err != nil {
		return none, err
	}
	if key != "" {
		sort, value, _ := strings.Cut(key, ":")
		n, err := strconv.ParseInt(value, 10, 64)
		if sort != q.Sort || err != nil {
			return none, apperr.New(apperr.CodeInvalid, "the cursor is not one of this list")
		}
		add(`(`+column+`, t.id)`+compare+`(?, ?)`, n, id)
	}
	size := page.Size()
	rows, err := s.st.Read().QueryContext(ctx, `SELECT `+columns+` WHERE `+strings.Join(where, " AND ")+` ORDER BY `+column+order+`, t.id`+order+` LIMIT ?`, append(args, size+1)...)
	items, err := store.Collect(rows, err, func(r *sql.Rows) (Task, error) { return scan(r.Scan) })
	if err != nil {
		return none, err
	}
	for i := range items {
		items[i].Mine = items[i].ownedBy(in[0].Actor)
	}
	return humakit.Paginate(items, size, func(t Task) (string, string) {
		n := t.UpdatedAt.UnixMilli()
		switch field {
		case "created_at":
			n = t.CreatedAt.UnixMilli()
		case "priority":
			n = map[string]int64{"low": 0, "normal": 1, "high": 2, "urgent": 3}[t.Priority]
		}
		return q.Sort + ":" + strconv.FormatInt(n, 10), t.ID
	}), nil
}

// Similar returns tasks of the space that may ask for the same, best first.
// It only compares words: a person decides whether one is a duplicate.
func (s *Service) Similar(ctx context.Context, sc spaces.Scope, text, exceptID string, limit int) ([]Task, error) {
	_, acc, err := sc.Look(ctx, s.st.Read())
	if err != nil || !acc.Read {
		return []Task{}, err
	}
	words := telling(text)
	if len(words) == 0 {
		return []Task{}, nil
	}
	match := terms(strings.Join(words, " "), " OR ")
	rows, err := s.st.Read().QueryContext(ctx, `SELECT `+columns+` JOIN (SELECT rowid AS r, bm25(task_search, 0, 5, 1, 0.5) AS score FROM task_search WHERE task_search MATCH ?) m ON m.r = t.seq
		WHERE t.space_id = ? AND t.id <> ? AND t.state <> 'withdrawn' ORDER BY m.score, t.id LIMIT 50`, match, sc.SpaceID, exceptID)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (Task, error) { return scan(r.Scan) })
	// One word in common says little when there are many.
	need := min(2, (len(words)+2)/3)
	list = slices.DeleteFunc(list, func(t Task) bool {
		said, n := strings.ToLower(t.Title+" "+t.Description), 0
		for _, w := range words {
			if strings.Contains(said, w) {
				n++
			}
		}
		return n < need
	})
	return list[:min(len(list), limit)], err
}

// filler are frequent words that say nothing about what a task wants.
const filler = " about after also because before could does from have into like more only should some somebody something that their them then there these they this want when where which while will with would your "

// telling returns the words of a text that say what it is about.
func telling(text string) []string {
	out := []string{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if utf8.RuneCountInString(w) >= 3 && !strings.Contains(filler, " "+w+" ") && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out[:min(len(out), 24)]
}

// Counts are how many tasks a space has in each state.
type Counts map[string]int

// Count counts the tasks of a space by state.
func (s *Service) Count(ctx context.Context, sc spaces.Scope) (Counts, error) {
	_, acc, err := sc.Look(ctx, s.st.Read())
	if err != nil || !acc.Read {
		return Counts{}, err
	}
	rows, err := s.st.Read().QueryContext(ctx, `SELECT state, count(*) FROM tasks WHERE space_id = ? GROUP BY state`, sc.SpaceID)
	out := Counts{}
	_, err = store.Collect(rows, err, func(r *sql.Rows) (struct{}, error) {
		var st string
		var n int
		err := r.Scan(&st, &n)
		out[st] = n
		return struct{}{}, err
	})
	return out, err
}

// ActivityEntry is something that happened to a task.
type ActivityEntry struct {
	Entry
	TaskKey   string `json:"task_key"`
	TaskTitle string `json:"task_title"`
	SpaceSlug string `json:"space_slug"`
}

// Activity returns what happened lately in the spaces, newest first, before a
// time unless it is zero.
func (s *Service) Activity(ctx context.Context, in []spaces.Scope, before time.Time, limit int) ([]ActivityEntry, error) {
	marks, args := []string{}, []any{}
	for _, sc := range in {
		_, acc, err := sc.Look(ctx, s.st.Read())
		if err != nil {
			return nil, err
		}
		if acc.Read {
			marks, args = append(marks, "?"), append(args, sc.SpaceID)
		}
	}
	if len(marks) == 0 {
		return []ActivityEntry{}, nil
	}
	cut := int64(1) << 62
	if !before.IsZero() {
		cut = before.UnixMilli()
	}
	rows, err := s.st.Read().QueryContext(ctx, `SELECT c.id, c.kind, c.author, c.body, c.created_at, t.task_key, t.title, s.slug FROM task_comments c
		JOIN tasks t ON t.id = c.task_id AND t.space_id = c.space_id JOIN spaces s ON s.id = t.space_id WHERE t.space_id IN (`+strings.Join(marks, ",")+`) AND c.created_at < ?
		ORDER BY c.created_at DESC, c.id DESC LIMIT ?`, append(args, cut, limit)...)
	return store.Collect(rows, err, func(r *sql.Rows) (a ActivityEntry, err error) {
		var at int64
		err = r.Scan(&a.ID, &a.Kind, &a.Author, &a.Body, &at, &a.TaskKey, &a.TaskTitle, &a.SpaceSlug)
		a.CreatedAt = time.UnixMilli(at).UTC()
		return a, err
	})
}
