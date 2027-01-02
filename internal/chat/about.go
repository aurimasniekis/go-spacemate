package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// ProjectSpace is the kind of a message with what a project's space answered.
// The bot posted it, but the words are neither the assistant's nor a person's.
const ProjectSpace = "project_space"

// ids are the IDs of messages as a JSON list.
func ids(list []Message) (string, error) {
	out := []string{}
	for _, m := range list {
		out = append(out, m.ID)
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// aboutSpace leaves out of a discussion on a platform what was said while it was
// about another space, and marks what a project's space answered. A direct
// message is one conversation whatever space it is about, and a channel can be
// moved to another space. What one space told must not reach another: not in a
// task, and not in a question.
func (s *Service) aboutSpace(ctx context.Context, inv invocation, space string, list []Message) ([]Message, error) {
	named, err := ids(list)
	if err != nil {
		return nil, err
	}
	rows, err := s.st.Read().QueryContext(ctx, `SELECT m.external_id FROM space_questions q JOIN conversation_messages m ON m.seq = q.message_seq
		WHERE q.conversation_id = ? AND q.outcome = 'answered' AND m.external_id IN (SELECT value FROM json_each(?))`, inv.conversation, named)
	said, err := store.Collect(rows, err, func(r *sql.Rows) (id string, err error) { err = r.Scan(&id); return id, err })
	if err != nil {
		return nil, err
	}
	in := inv.in
	// A conversation on the web stays with its space.
	if in.Platform == Web {
		return marked(list, said), nil
	}
	// The last request about another space.
	var last sql.NullString
	err = s.st.Read().QueryRowContext(ctx, `SELECT json_extract(request, '$.message.at') FROM invocations WHERE conversation_id = ? AND id <> ? AND about_space NOT IN ('', ?)
		AND seq < (SELECT seq FROM invocations WHERE id = ?) ORDER BY seq DESC LIMIT 1`, inv.conversation, inv.id, space, inv.id).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var until time.Time
	if last.String != "" {
		if until, err = time.Parse(time.RFC3339, last.String); err != nil {
			return nil, err
		}
	}
	// What the bot posted here says itself which space it is about.
	type post struct {
		id, key, space string
		answer         bool
	}
	rows, err = s.st.Read().QueryContext(ctx, `SELECT o.external_id, o.dedupe_key, coalesce(t.space_id, i.about_space, q.space_id, ''), coalesce(q.outcome = 'answered' AND o.kind = 'answer', 0) FROM outgoing_messages o
		LEFT JOIN tasks t ON t.id = o.task_id LEFT JOIN invocations i ON i.id = substr(o.dedupe_key, 8) AND o.dedupe_key LIKE 'answer:%'
		LEFT JOIN space_questions q ON q.id = substr(o.dedupe_key, 10, instr(substr(o.dedupe_key, 10) || ':', ':') - 1) AND o.dedupe_key LIKE 'question:%'
		WHERE (o.external_id <> '' AND o.external_id IN (SELECT value FROM json_each(?1)) OR o.dedupe_key IN (SELECT value FROM json_each(?1)))
		AND o.platform = ?2 AND json_extract(o.destination, '$.installation') = ?3 AND json_extract(o.destination, '$.channel_id') IN (?4, ?5)`,
		named, in.Platform, in.Installation, in.ChannelID, in.Person.ExternalID)
	posts, err := store.Collect(rows, err, func(r *sql.Rows) (p post, err error) { err = r.Scan(&p.id, &p.key, &p.space, &p.answer); return p, err })
	if err != nil {
		return nil, err
	}
	// A file of a release is a post of its own, and the platform may only tell
	// the ID of the file.
	with := map[string][]string{}
	shared := []string{}
	for _, m := range list {
		shared = append(shared, m.ID)
		for _, f := range m.Attached {
			with[m.ID], shared = append(with[m.ID], f.ID), append(shared, f.ID)
		}
	}
	b, err := json.Marshal(shared)
	if err != nil {
		return nil, err
	}
	// Telegram counts message IDs in each chat; Slack's file IDs are its own.
	rows, err = s.st.Read().QueryContext(ctx, `SELECT x.external_id, t.space_id FROM task_release_files x JOIN task_releases l ON l.id = x.release_id JOIN tasks t ON t.id = l.task_id
		JOIN outgoing_messages o ON o.dedupe_key = 'share:' || l.id || ':' || l.posts
		WHERE x.external_id <> '' AND x.external_id IN (SELECT value FROM json_each(?1)) AND o.platform = ?2 AND json_extract(o.destination, '$.installation') = ?3
		AND (o.platform <> 'telegram' OR json_extract(o.destination, '$.channel_id') IN (?4, ?5))`, string(b), in.Platform, in.Installation, in.ChannelID, in.Person.ExternalID)
	sent := map[string]string{}
	_, err = store.Collect(rows, err, func(r *sql.Rows) (struct{}, error) {
		var id, of string
		err := r.Scan(&id, &of)
		sent[id] = of
		return struct{}{}, err
	})
	if err != nil {
		return nil, err
	}
	about := map[string]string{}
	for _, m := range list {
		for _, id := range append(with[m.ID], m.ID) {
			if of := sent[id]; of != "" {
				about[m.ID] = of
			}
		}
	}
	for _, p := range posts {
		about[p.id], about[p.key] = p.space, p.space
		if p.answer {
			said = append(said, p.id, p.key)
		}
	}
	kept, dropped := []Message{}, false
	for _, m := range list {
		of, known := about[m.ID]
		switch {
		case m.ID == in.Message.ID:
			dropped = false
		case !until.IsZero() && !m.At.After(until), known && of != "" && of != space:
			dropped = true
		case m.Kind == Human || known && of == space:
			dropped = false
		}
		// A long message is posted in parts, and only the first is known: the
		// others follow it.
		if !dropped {
			kept = append(kept, m)
		}
	}
	return marked(kept, said), nil
}

func marked(list []Message, said []string) []Message {
	for i, m := range list {
		if m.Kind == Assistant && slices.Contains(said, m.ID) {
			list[i].Kind = ProjectSpace
		}
	}
	return list
}
