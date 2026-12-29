package chat_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/chat"
)

// SpaceMate names the files of a proposal from the task, whatever the model
// says about them.
func TestAnswerNamesFilesOfTheTask(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.Work()
	w.brain.Think(func(t *apptest.Turn) string {
		if key := t.Propose("Fix it", ""); !strings.HasPrefix(key, "ORB") {
			return key
		}
		return "Done, with the picture and the log."
	})
	th := w.with(w.sarah, upload(t, w.sarah, "shot.png", picture(t, 8)).ID)
	answer := func(n int) string {
		t.Helper()
		got := w.answered(w.sarah, th.ID, n)
		return got.Messages[len(got.Messages)-1].Text
	}
	if got := answer(1); !strings.Contains(got, "waits for review. Files: `shot.png`.") {
		t.Errorf("one file: %q", got)
	}
	if !strings.Contains(w.brain.Last().System, "name only files the tool listed") {
		t.Error("the model is not told")
	}
	w.brain.Think(func(t *apptest.Turn) string {
		t.Call("create_task_proposal", map[string]any{"title": "Without", "description": "", "files": []string{}})
		return "Done."
	})
	w.sarah.Want(200, "POST", "/api/v1/conversations/"+th.ID+"/messages", map[string]any{"text": "another"}, nil)
	if got := answer(2); !strings.Contains(got, "waits for review. No files.") {
		t.Errorf("no files: %q", got)
	}
	ids := []string{}
	for i := range 4 {
		ids = append(ids, upload(t, w.sarah, fmt.Sprintf("log%d.txt", i), fmt.Appendf(nil, "%d", i)).ID)
	}
	w.brain.Think(func(t *apptest.Turn) string {
		t.Call("add_files_to_proposal", map[string]any{"key": "ORB-1", "files": ids})
		return "Added."
	})
	w.more(th.ID, 3, "add these", ids...)
	if got := answer(3); !strings.Contains(got, "ORB-1](") || !strings.Contains(got, "Files: 5.") {
		t.Errorf("many files: %q", got)
	}
}

// The list's query leaves out the threads of a space the person cannot read,
// also those they wrote in.
func TestListQueryLeavesOutSpacesOfOthers(t *testing.T) {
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
		for id, space := range map[string]string{"cnv_in": w.orbit.ID, "cnv_left": w.foreman.ID} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO conversations (id, platform, installation, channel_id, thread_id, space_id, private, created_at, updated_at) VALUES (?, 'slack', 'T1', 'C1', ?, ?, 0, 1, 1)`, id, id, space); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO conversation_messages (conversation_id, external_id, author_id, author_name, author_kind, kind, content, sent_at, stored_at) VALUES (?, 'm', 'U1', 'x', 'human', 'trigger', 'x', 1, 1)`, id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM space_members WHERE user_id = ? AND space_id = ?`, me.ID, w.foreman.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got, err := chat.Candidates(t.Context(), w.Chat, me.ID)
	if err != nil || !slices.Equal(got, []string{"cnv_in"}) {
		t.Errorf("the query takes %v, %v", got, err)
	}
}
