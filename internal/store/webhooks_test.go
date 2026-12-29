package store_test

import (
	"database/sql"
	"log/slog"
	"slices"
	"testing"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auditchain"

	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Webhooks from before their creator was stored keep running as they are. Who
// added them comes from the audit log, where it still says so.
func TestMigrationToWebhookCreator(t *testing.T) {
	path, db := before(t, 6)
	if _, err := db.Write().ExecContext(t.Context(), `
		INSERT INTO users (id, username, display_name, created_at, updated_at) VALUES ('usr_ann', 'ann', 'Ann Arbor', 1, 1), ('usr_bo', 'bo', '', 1, 1);
		INSERT INTO webhooks (id, name, url, enabled, secret, created_at, updated_at, version) VALUES
			('ann', 'a', 'https://example.com/a', 1, x'01', 1, 2, 3), ('bo', 'b', 'https://example.com/b', 0, x'02', 1, 1, 1),
			('gone', 'c', 'https://example.com/c', 1, x'03', 1, 1, 1), ('old', 'd', 'https://example.com/d', 1, x'04', 1, 1, 1),
			('system', 'e', 'https://example.com/e', 1, x'05', 1, 1, 1);
		INSERT INTO webhook_deliveries (id, webhook_id, event_id, event_type, payload, status, next_attempt_at, created_at)
			VALUES ('whd', 'ann', 'evt', 'user.created', x'7b7d', 'pending', 1, 1);`); err != nil {
		t.Fatal(err)
	}
	chain, err := auditchain.New(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	log := audit.New(chain)
	record := func(kind, id, name, action, hook string) {
		t.Helper()
		ctx := audit.WithActor(t.Context(), audit.Actor{Kind: kind, ID: id, Name: name})
		if err := log.Record(ctx, audit.Event{Action: action, Target: audit.Target{Kind: "webhook", ID: hook}}); err != nil {
			t.Fatal(err)
		}
	}
	record(audit.KindUser, "usr_ann", "ann", "webhook.create", "ann")
	record(audit.KindUser, "usr_bo", "bo", "webhook.create", "bo")
	record(audit.KindUser, "usr_cy", "cy", "webhook.create", "gone")  // an account that is deleted
	record(audit.KindUser, "usr_ann", "ann", "webhook.update", "old") // only its creation is pruned
	record("system", "demo", "demo", "webhook.create", "system")
	record(audit.KindUser, "usr_bo", "bo", "webhook.update", "ann") // a change does not make it theirs
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := store.Open(t.Context(), path, wrapper(t, 1), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	rows, err := s.Read().QueryContext(t.Context(), `SELECT id || ' ' || enabled || ' ' || version || ' ' || created_by_id || '/' || created_by_name FROM webhooks ORDER BY name`)
	got, err := store.Collect(rows, err, func(r *sql.Rows) (line string, err error) { return line, r.Scan(&line) })
	want := []string{"ann 1 3 usr_ann/Ann Arbor", "bo 0 1 usr_bo/bo", "gone 1 1 usr_cy/cy", "old 1 1 /", "system 1 1 /"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("webhooks %q, %v", got, err)
	}
	var waiting int
	if err := s.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM webhook_deliveries`).Scan(&waiting); err != nil || waiting != 1 {
		t.Errorf("%d deliveries, %v", waiting, err)
	}
}
