package chat_test

import (
	"bufio"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
)

// narrowed returns a token of sarah, who is also in foreman, for orbit only.
func (w *world) narrowed() *apptest.Client {
	w.t.Helper()
	var me struct {
		User struct{ ID string }
	}
	w.sarah.Want(200, "GET", "/api/v1/auth/me", nil, &me)
	w.admin.Want(204, "PUT", "/api/v1/spaces/"+w.foreman.ID+"/members/"+me.User.ID, map[string]string{"role": "contributor"}, nil)
	var issued struct{ Token, ID string }
	w.sarah.Want(201, "POST", "/api/v1/auth/tokens", map[string]any{"name": "narrow", "permissions": []map[string]string{{"object": "assistant", "action": "use"}}}, &issued)
	w.sarah.Want(204, "PUT", "/api/v1/clients/"+issued.ID+"/policy", map[string]any{"token_id": issued.ID, "space_ids": []string{w.orbit.ID}, "inquiry_access": "technical_read_only", "requests_per_hour": 0}, nil)
	return w.WithToken(issued.Token)
}

func (w *world) in(space, text string) (id string) {
	w.t.Helper()
	var th struct{ ID string }
	w.sarah.Want(201, "POST", "/api/v1/conversations", map[string]string{"space_id": space, "text": text}, &th)
	return th.ID
}

// What a narrowed token may see is not crowded out by newer conversations that
// it may not.
func TestNarrowedTokenListsItsOlderConversations(t *testing.T) {
	t.Parallel()
	w := setup(t)
	token := w.narrowed()
	old := w.in("orbit", "old")
	newer := w.in("foreman", "newer")
	// As many as the list looks at, all newer than the one in orbit.
	if _, err := w.Store.Write().ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300)
		INSERT INTO conversations (id, platform, thread_id, space_id, private, user_id, created_at, updated_at)
		SELECT 'cnv_many' || i, platform, 'many' || i, space_id, private, user_id, created_at, updated_at + i FROM conversations, n WHERE id = ?`, newer); err != nil {
		t.Fatal(err)
	}
	var list struct{ Items []struct{ ID string } }
	token.Want(200, "GET", "/api/v1/conversations", nil, &list)
	if len(list.Items) != 1 || list.Items[0].ID != old {
		t.Errorf("the token sees %v, want %s", list.Items, old)
	}
}

func TestNarrowedTokenHearsOfDeletionsInItsSpacesOnly(t *testing.T) {
	t.Parallel()
	w := setup(t)
	token := w.narrowed()
	inside, outside := w.in("orbit", "inside"), w.in("foreman", "outside")

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	res := token.Do(ctx, "GET", "/api/v1/changes?live=1", nil, nil)
	defer func() { _ = res.Body.Close() }()
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() && sc.Text() != "event: position" {
	}
	w.sarah.Want(204, "DELETE", "/api/v1/conversations/"+outside, nil, nil)
	w.sarah.Want(204, "DELETE", "/api/v1/conversations/"+inside, nil, nil)
	var got string
	for sc.Scan() {
		got += sc.Text() + "\n"
		if strings.Contains(sc.Text(), `"id":"`+inside+`","action":"deleted"`) {
			break
		}
	}
	if !strings.Contains(got, inside) || strings.Contains(got, outside) {
		t.Errorf("the token heard: %s, %v", got, sc.Err())
	}
}
