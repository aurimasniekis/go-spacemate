package store_test

import (
	"log/slog"
	"path/filepath"
	"slices"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/auth/sqlstore"
	"github.com/aurimasniekis/go-x/changefeed"
	"github.com/aurimasniekis/go-x/outbox"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/sqlkeystore"
	"github.com/aurimasniekis/go-x/sqlmigrate"

	"github.com/aurimasniekis/go-spacemate/internal/store"
	"github.com/aurimasniekis/go-spacemate/migrations"
)

// before makes a database as a version without the application's migration number
// and those after it left it.
func before(t *testing.T, number int) (path string, db *sqlitedb.DB) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "spacemate.db")
	db, err := sqlitedb.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{sqlstore.Install(t.Context(), db), sqlkeystore.Install(t.Context(), db), changefeed.Install(t.Context(), db.Write()), outbox.Install(t.Context(), db.Write()), auditchain.Install(t.Context(), db.Write())} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, set := range migrations.Sets() {
		list, err := sqlmigrate.Load(set.Files)
		if err != nil {
			t.Fatal(err)
		}
		if set.Table == "app_migrations" {
			list = slices.DeleteFunc(list, func(m sqlmigrate.Migration) bool { return m.Version >= int64(number) })
		}
		m, err := sqlmigrate.New(list, sqlmigrate.WithTable(set.Table))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Up(t.Context(), db.Write()); err != nil {
			t.Fatal(err)
		}
	}
	return path, db
}

// A database from before there were files gets their tables, keeps its tasks
// and learns when the closed ones were closed.
func TestMigrationToFiles(t *testing.T) {
	path, db := before(t, 3)
	if _, err := db.Write().ExecContext(t.Context(), `
		INSERT INTO spaces (id, upstream_id, slug, name, task_prefix, created_at, updated_at) VALUES ('spc', 'up', 'orbit', 'Orbit', 'ORB', 1, 1);
		INSERT INTO tasks (id, space_id, number, task_key, title, type, priority, suggested_priority, state, requester_name, source, created_at, updated_at) VALUES
			('open', 'spc', 1, 'ORB-1', 't', 'bug', 'low', 'low', 'proposed', 'Sarah', 'web', 1, 5), ('done', 'spc', 2, 'ORB-2', 't', 'bug', 'low', 'low', 'done', 'Sarah', 'web', 1, 7);
		INSERT INTO task_revisions (task_id, revision, space_id, title, description, type, priority, labels, acceptance, author, created_at)
			VALUES ('open', 1, 'spc', 't', '', 'bug', 'low', '[]', '[]', 'Sarah', 1);`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := store.Open(t.Context(), path, wrapper(t, 1), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	var open, done, files string
	if err := s.Read().QueryRowContext(t.Context(), `SELECT (SELECT coalesce(closed_at, 'no') FROM tasks WHERE id = 'open'), (SELECT closed_at FROM tasks WHERE id = 'done'),
		(SELECT files FROM task_revisions) || (SELECT count(*) FROM files)`).Scan(&open, &done, &files); err != nil || open != "no" || done != "7" || files != "[]0" {
		t.Errorf("open %s, done %s, files %s, %v", open, done, files, err)
	}
	if _, err := s.Write().ExecContext(t.Context(), `UPDATE task_revisions SET files = '[1]'`); err == nil {
		t.Error("a revision can be changed")
	}
}
