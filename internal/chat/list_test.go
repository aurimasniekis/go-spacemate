package chat_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
)

// What a person may not see takes no place in their list, however much of it is
// newer.
func TestListCountsOnlyWhatIsSeen(t *testing.T) {
	t.Parallel()
	w := setup(t)
	var me struct{ ID string }
	if err := w.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM users WHERE username = 'sarah'`).Scan(&me.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.Store.Tx(t.Context(), "test", func(tx *sqlitedb.Tx) error {
		ctx := context.WithoutCancel(t.Context())
		if _, err := tx.ExecContext(ctx, `INSERT INTO external_identities (id, platform, installation, external_id, user_id, created_at, updated_at) VALUES ('idn_sarah', 'slack', 'T1', 'U1', ?, 1, 1)`, me.ID); err != nil {
			return err
		}
		add := func(id, platform, space string, private bool, user any, at int, author string) error {
			if _, err := tx.ExecContext(ctx, `INSERT INTO conversations (id, platform, installation, channel_id, thread_id, space_id, private, user_id, created_at, updated_at) VALUES (?, ?, 'T1', 'C1', ?, ?, ?, ?, 1, ?)`,
				id, platform, id, space, private, user, at); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO conversation_messages (conversation_id, external_id, author_id, author_name, author_kind, kind, content, sent_at, stored_at) VALUES (?, 'm', ?, 'x', 'human', 'trigger', 'x', 1, 1)`, id, author)
			return err
		}
		if err := add("cnv_wrote", "slack", w.orbit.ID, false, nil, 10, "U1"); err != nil {
			return err
		}
		if err := add("cnv_mine", "web", w.orbit.ID, true, me.ID, 10, me.ID); err != nil {
			return err
		}
		for i := range 350 {
			// All at the same time, as after an import.
			if err := add(fmt.Sprintf("cnv_other%03d", i), "slack", w.orbit.ID, false, nil, 1000, "U2"); err != nil {
				return err
			}
			if err := add(fmt.Sprintf("cnv_foreman%03d", i), "web", w.foreman.ID, true, me.ID, 1000, me.ID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	list := func(c *apptest.Client, query string) (ids []string) {
		t.Helper()
		var out struct{ Items []chat.Conversation }
		c.Want(200, "GET", "/api/v1/conversations"+query, nil, &out)
		for _, x := range out.Items {
			ids = append(ids, x.ID)
		}
		return ids
	}
	if got := list(w.sarah, "?space=orbit"); len(got) != 2 {
		t.Errorf("in the space: %v", got)
	}
	if got := list(w.sarah, ""); len(got) != 100 {
		t.Errorf("everywhere: %d", len(got))
	}
	// A token for one space.
	var issued struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	w.sarah.Want(201, "POST", "/api/v1/auth/tokens", map[string]any{"name": "one space", "permissions": []map[string]string{{"object": "assistant", "action": "use"}, {"object": "tasks", "action": "read"}}}, &issued)
	w.sarah.Want(204, "PUT", "/api/v1/clients/"+issued.ID+"/policy", map[string]any{"token_id": issued.ID, "space_ids": []string{w.orbit.ID}, "inquiry_access": "disabled", "requests_per_hour": 0}, nil)
	if got := list(w.WithToken(issued.Token), ""); len(got) != 2 {
		t.Errorf("with a token: %v", got)
	}
	// Whoever reviews in the space sees the threads.
	if got := list(w.admin, "?space=orbit"); len(got) != 100 {
		t.Errorf("an administrator sees %d", len(got))
	}
}
