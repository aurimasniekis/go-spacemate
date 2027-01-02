package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// rebuilt are the tables whose list of platforms was a CHECK. Dropping one of
// them deletes the rows of others, unless foreign keys are off.
//
//nolint:gochecknoglobals // read-only
var rebuilt = []string{"external_identities", "chat_bindings", "tasks", "conversations"}

const platformRows = `
	INSERT INTO users (id, username, created_at, updated_at) VALUES ('usr', 'sarah', 1, 1);
	INSERT INTO spaces (id, upstream_id, slug, name, task_prefix, last_number, created_at, updated_at) VALUES ('spc', 'up', 'orbit', 'Orbit', 'ORB', 3, 1, 1);
	INSERT INTO space_members (space_id, user_id, role, created_at) VALUES ('spc', 'usr', 'manager', 1);
	INSERT INTO external_identities (id, platform, installation, external_id, display_name, is_foreign, user_id, linked_at, active_space, created_at, updated_at, separated) VALUES
		('idn1', 'slack', 'T1', 'U1', 'Petra', 1, 'usr', 5, 'spc', 1, 2, 0), ('idn2', 'telegram', '7', '8', 'Jonas', 0, NULL, NULL, NULL, 3, 4, 1);
	INSERT INTO chat_bindings (id, platform, installation, channel_id, topic_id, name, space_id, enabled, reply_triggers, allow_proposals, allow_foreign, inquiry_access, notify, created_by, created_at, updated_at, version) VALUES
		('chn1', 'slack', 'T1', 'C1', '', '#orbit', 'spc', 1, 0, 0, 1, 'documentation', 0, 'discovery', 1, 2, 3), ('chn2', 'telegram', '7', '-1001', '4', 'Orbit', NULL, 0, 1, 1, 0, 'board_only', 1, '', 4, 5, 6);
	INSERT INTO conversations (id, platform, installation, channel_id, thread_id, space_id, private, user_id, identity_id, title, url, created_at, updated_at) VALUES
		('cnv1', 'web', '', '', 'w', 'spc', 1, 'usr', NULL, 'one', '', 1, 2), ('cnv2', 'slack', 'T1', 'C1', '1.0', 'spc', 0, NULL, NULL, 'two', 'https://example.com/2', 3, 4),
		('cnv3', 'telegram', '7', '8', '', NULL, 1, NULL, 'idn2', 'three', '', 5, 6);
	INSERT INTO tasks (seq, id, space_id, number, task_key, title, description, type, priority, suggested_priority, labels, acceptance, state, revision, approved_revision, duplicate_of, reviewer_id, requester_user,
		requester_identity, requester_name, source, source_url, source_message, conversation_id, origin_key, created_at, updated_at, version, closed_at) VALUES
		(4, 'tsk1', 'spc', 1, 'ORB-1', 'Export to CSV', 'd', 'bug', 'low', 'high', '["a"]', '["b"]', 'done', 2, 2, NULL, 'usr', 'usr', 'idn1', 'Petra', 'slack', 'https://example.com', 'm', 'cnv2', 'k1', 1, 2, 3, 9),
		(9, 'tsk2', 'spc', 3, 'ORB-3', 'Export again', '', 'other', 'normal', 'normal', '[]', '[]', 'duplicate', 1, NULL, 'tsk1', NULL, NULL, 'idn2', 'Jonas', 'telegram', '', '', 'cnv3', NULL, 4, 5, 6, NULL);
	INSERT INTO task_search (rowid, task_key, title, description, comments) VALUES (4, 'ORB-1', 'Export to CSV', 'd', 'semicolon'), (9, 'ORB-3', 'Export again', '', '');
	INSERT INTO task_keys (task_key, task_id) VALUES ('ORB-1', 'tsk1'), ('ORB-3', 'tsk2');
	INSERT INTO task_revisions (task_id, revision, space_id, title, description, type, priority, labels, acceptance, author, created_at) VALUES ('tsk1', 1, 'spc', 't', '', 'bug', 'low', '[]', '[]', 'Petra', 1), ('tsk1', 2, 'spc', 't', '', 'bug', 'low', '[]', '[]', 'Petra', 2);
	INSERT INTO task_comments (id, task_id, space_id, kind, author, body, created_at) VALUES ('cmt', 'tsk1', 'spc', 'comment', 'Petra', 'b', 1);
	INSERT INTO task_reviews (id, task_id, revision, decision, reviewer_id, reviewer_name, space_id, priority, correlation_id, created_at) VALUES ('rev', 'tsk1', 2, 'approved', 'usr', 'Sarah', 'spc', 'low', 'cor', 1);
	INSERT INTO deliveries (id, task_id, revision, review_id, connection, upstream_space, correlation_id, title, body, urgency, state, next_attempt_at, created_at, updated_at) VALUES ('dlv', 'tsk1', 2, 'rev', 'primary', 'up', 'cor', 't', 'b', 'low', 'delivered', 1, 1, 1);
	INSERT INTO upstream_references (delivery_id, kind, ref_id, checked_at) VALUES ('dlv', 'task', 'x', 1);
	INSERT INTO conversation_messages (seq, conversation_id, external_id, author_id, author_name, author_kind, kind, content, sent_at, stored_at) VALUES (1, 'cnv1', 'a', 'usr', 'Sarah', 'human', 'trigger', 'hello', 1, 1), (5, 'cnv2', 'b', 'U1', 'Petra', 'human', 'context', 'there', 2, 2);
	INSERT INTO conversation_summaries (conversation_id, source_hash, first_message, last_message, messages, summary, created_at) VALUES ('cnv2', 'h', 'b', 'b', 1, 's', 1);
	INSERT INTO invocations (id, seq, dedupe_key, conversation_id, requester, request, state, next_attempt_at, created_at) VALUES ('inv', 1, 'slack:1', 'cnv2', 'idn1', '{}', 'done', 1, 1);
	INSERT INTO assistant_tool_calls (invocation_id, tool, outcome, duration_ms, at) VALUES ('inv', 'list_tasks', 'ok', 1, 1);
	INSERT INTO outgoing_messages (id, seq, dedupe_key, platform, kind, conversation_id, task_id, destination, body, state, next_attempt_at, created_at) VALUES ('out', 1, 'answer:inv', 'slack', 'answer', 'cnv2', 'tsk1', '{}', 'b', 'pending', 1, 1);
	INSERT INTO notifications (id, user_id, kind, task_id, text, created_at) VALUES ('ntf', 'usr', 'create', 'tsk1', 't', 1);
	INSERT INTO files (id, name, state, source, added_by, created_at) VALUES ('fil', 'a.txt', 'stored', 'slack', 'idn1', 1);
	INSERT INTO file_contents (file_id, content) VALUES ('fil', x'61');
	INSERT INTO message_files (message, file_id, position) VALUES (5, 'fil', 0);
	INSERT INTO task_files (task_id, file_id, position, added_by) VALUES ('tsk1', 'fil', 0, 'idn1');
	INSERT INTO delivery_files (delivery_id, file_id, position, upload_key) VALUES ('dlv', 'fil', 0, 'up1');
	INSERT INTO task_results (task_id, body, received_at) VALUES ('tsk1', 'r', 1);
	INSERT INTO task_releases (id, task_id, number, body, released_by, released_name, state, created_at) VALUES ('rel', 'tsk1', 1, 'b', 'usr', 'Sarah', 'posted', 1);`

func texts(ctx context.Context, t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.QueryContext(ctx, query, args...)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (string, error) {
		names, err := r.Columns()
		if err != nil {
			return "", err
		}
		cells, to := make([]any, len(names)), make([]any, len(names))
		for i := range cells {
			to[i] = &cells[i]
		}
		err = r.Scan(to...)
		var b strings.Builder
		for i, c := range cells {
			fmt.Fprintf(&b, "%s=%v|", names[i], c)
		}
		return b.String(), err
	})
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return list
}

func words(ctx context.Context, t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.QueryContext(ctx, query, args...)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (s string, err error) { err = r.Scan(&s); return s, err })
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return list
}

// content is every row of the tables, with the columns they had.
func content(t *testing.T, db *sql.DB, columns map[string][]string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for table, names := range columns {
		out[table] = texts(t.Context(), t, db, "SELECT "+strings.Join(names, ", ")+" FROM "+table+" ORDER BY 1, 2")
	}
	return out
}

// schema is every table, index and trigger but the rebuilt tables themselves,
// and those that a later migration adds columns to.
func schema(t *testing.T, db *sql.DB) []string {
	t.Helper()
	return slices.DeleteFunc(texts(t.Context(), t, db, `SELECT type, name, tbl_name, coalesce(sql, '') FROM sqlite_master ORDER BY type, name`), func(s string) bool {
		return slices.ContainsFunc(append(slices.Clone(rebuilt), "webhooks", "invocations", "notifications"), func(n string) bool { return strings.HasPrefix(s, "type=table|name="+n+"|") })
	})
}

// shape is what the rebuilt tables ask of a row, column by column.
func shape(t *testing.T, db *sql.DB) (out []string) {
	t.Helper()
	for _, n := range rebuilt {
		for _, q := range []string{
			`SELECT ? AS tbl, name, type, "notnull", dflt_value, pk FROM pragma_table_info(?1) WHERE name NOT IN ('members_only', 'shared', 'checked')`,
			`SELECT ? AS tbl, "from", "table", "to", on_delete FROM pragma_foreign_key_list(?1)`,
			`SELECT ? AS tbl, l."unique", l.origin, i.seqno, i.name FROM pragma_index_list(?1) l JOIN pragma_index_info(l.name) i WHERE l.name <> 'conversations_thread'`,
		} {
			out = append(out, texts(t.Context(), t, db, q, n)...)
		}
	}
	slices.Sort(out)
	return out
}

// The rebuilt tables take a new platform, and nothing that was stored is lost:
// neither in them nor in a table that points to one.
func TestMigrationToPlatforms(t *testing.T) {
	path, db := before(t, 5)
	if _, err := db.Write().ExecContext(t.Context(), platformRows); err != nil {
		t.Fatal(err)
	}
	columns := map[string][]string{}
	for _, table := range words(t.Context(), t, db.Read(), `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE '%\_migrations' ESCAPE '\' AND name NOT LIKE 'task\_search\_%' ESCAPE '\'`) {
		if n := words(t.Context(), t, db.Read(), "SELECT count(*) FROM "+table); n[0] != "0" {
			columns[table] = words(t.Context(), t, db.Read(), `SELECT name FROM pragma_table_info(?)`, table)
		}
	}
	// Whatever points to a rebuilt table, also through another one.
	atRisk := slices.Clone(rebuilt)
	for i := 0; i < len(atRisk); i++ {
		for _, n := range words(t.Context(), t, db.Read(), `SELECT DISTINCT m.name FROM sqlite_master m JOIN pragma_foreign_key_list(m.name) f WHERE m.type = 'table' AND f."table" = ?`, atRisk[i]) {
			if !slices.Contains(atRisk, n) {
				atRisk = append(atRisk, n)
			}
		}
	}
	for _, n := range atRisk {
		if columns[n] == nil {
			t.Errorf("the test has no row in %s, which could lose some", n)
		}
	}
	if len(atRisk) < 20 {
		t.Errorf("only %d tables point to the rebuilt ones: %v", len(atRisk), atRisk)
	}
	was, had, asked := content(t, db.Read(), columns), schema(t, db.Read()), shape(t, db.Read())
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for _, when := range []string{"the upgrade", "a second run"} {
		s, err := store.Open(t.Context(), path, wrapper(t, 1), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		now := content(t, s.Read(), columns)
		for _, table := range slices.Sorted(maps.Keys(was)) {
			if !slices.Equal(was[table], now[table]) {
				t.Errorf("after %s %s has\n%s\ninstead of\n%s", when, table, strings.Join(now[table], "\n"), strings.Join(was[table], "\n"))
			}
		}
		has := schema(t, s.Read())
		for _, x := range had {
			if !slices.Contains(has, x) {
				t.Errorf("after %s this is gone or another: %s", when, x)
			}
		}
		if asks := shape(t, s.Read()); !slices.Equal(asked, asks) {
			t.Errorf("after %s the rebuilt tables are\n%s\ninstead of\n%s", when, strings.Join(asks, "\n"), strings.Join(asked, "\n"))
		}
		if left := words(t.Context(), t, s.Read(), `SELECT name FROM sqlite_master WHERE name LIKE '%\_new' ESCAPE '\'`); len(left) > 0 {
			t.Errorf("after %s there are still %v", when, left)
		}
		if broken := texts(t.Context(), t, s.Read(), `PRAGMA foreign_key_check`); len(broken) > 0 {
			t.Errorf("after %s these point to nothing: %v", when, broken)
		}
		if err := s.IntegrityCheck(t.Context()); err != nil {
			t.Errorf("after %s: %v", when, err)
		}
		if err := s.VerifyPragmas(t.Context()); err != nil {
			t.Errorf("after %s: %v", when, err)
		}
		if found := words(t.Context(), t, s.Read(), `SELECT t.task_key FROM task_search JOIN tasks t ON t.seq = task_search.rowid WHERE task_search MATCH 'semicolon'`); !slices.Equal(found, []string{"ORB-1"}) {
			t.Errorf("after %s the search finds %v", when, found)
		}
		if when == "the upgrade" {
			// As if the server had stopped before the version was recorded, and
			// so before any later migration.
			if _, err := s.Write().ExecContext(t.Context(), `DELETE FROM app_migrations WHERE version >= 5;
				ALTER TABLE webhooks DROP COLUMN created_by_id; ALTER TABLE webhooks DROP COLUMN created_by_name;
				DROP TRIGGER conversations_forget_questions; DROP TABLE space_questions; DROP TABLE task_release_files; DROP TABLE task_handovers; DROP INDEX outgoing_messages_external; ALTER TABLE invocations DROP COLUMN about_space;
				DROP INDEX notifications_conversation; ALTER TABLE notifications DROP COLUMN conversation_id;
				DROP INDEX conversations_thread; ALTER TABLE conversations DROP COLUMN shared; ALTER TABLE conversations DROP COLUMN checked`); err != nil {
				t.Fatal(err)
			}
		} else {
			afterwards(t, s)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// afterwards looks at what the rebuilt tables allow and refuse.
func afterwards(t *testing.T, s *store.Store) {
	t.Helper()
	exec := func(query string) error {
		_, err := s.Write().ExecContext(t.Context(), query)
		return err
	}
	for _, q := range []string{
		`INSERT INTO external_identities (id, platform, installation, external_id, created_at, updated_at) VALUES ('idn9', 'discord', '1', '2', 1, 1)`,
		`INSERT INTO chat_bindings (id, platform, installation, channel_id, reply_triggers, members_only, created_at, updated_at) VALUES ('chn9', 'discord', '1', '3', 1, 1, 1, 1)`,
		`INSERT INTO conversations (id, platform, thread_id, private, identity_id, created_at, updated_at) VALUES ('cnv9', 'discord', '4', 1, 'idn9', 1, 1)`,
		`UPDATE tasks SET source = 'discord' WHERE id = 'tsk2'`,
	} {
		if err := exec(q); err != nil {
			t.Errorf("a new platform is refused: %v in %s", err, q)
		}
	}
	for _, q := range []string{
		`UPDATE chat_bindings SET reply_triggers = 1 WHERE platform = 'slack'`,
		`INSERT INTO chat_bindings (id, platform, installation, channel_id, created_at, updated_at) VALUES ('chn8', 'slack', 'T1', 'C1', 1, 1)`,
		`INSERT INTO tasks (id, space_id, number, task_key, title, type, priority, suggested_priority, state, requester_name, source, created_at, updated_at) VALUES ('tsk9', 'nowhere', 1, 'X-1', 't', 'bug', 'low', 'low', 'ready', 'n', 'web', 1, 1)`,
		`UPDATE tasks SET state = 'unknown'`,
	} {
		if exec(q) == nil {
			t.Errorf("this was allowed: %s", q)
		}
	}
	if open := words(t.Context(), t, s.Read(), `SELECT count(*) FROM chat_bindings WHERE members_only = 0`); open[0] != "2" {
		t.Errorf("%s of the two old channels are as open as before", open[0])
	}
	// Nobody knows which space an old request was about.
	if about := words(t.Context(), t, s.Read(), `SELECT about_space FROM invocations`); !slices.Equal(about, []string{"-"}) {
		t.Errorf("the old requests are about %q", about)
	}
	// Deleting still reaches what belongs to a conversation.
	if err := exec(`DELETE FROM external_identities WHERE id = 'idn2'`); err != nil {
		t.Error(err)
	}
	if left := words(t.Context(), t, s.Read(), `SELECT (SELECT count(*) FROM conversations WHERE id = 'cnv3') || (SELECT count(*) FROM tasks WHERE id = 'tsk2' AND requester_identity IS NULL)`); left[0] != "01" {
		t.Errorf("after deleting an identity: %s", left[0])
	}
}
