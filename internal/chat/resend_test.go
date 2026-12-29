package chat_test

import (
	"slices"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
)

// The answer to a send can be lost. Sending the same again must not say it
// twice, and what cannot be sent says which file and why.
func TestSendingAgain(t *testing.T) {
	t.Parallel()
	w := setup(t)
	said := func(th chat.Thread) (n int) {
		for _, m := range th.Messages {
			if m.Role == "trigger" {
				n++
			}
		}
		return n
	}
	a, b := upload(t, w.sarah, "a.txt", []byte("a")).ID, upload(t, w.sarah, "b.txt", []byte("b")).ID
	start := map[string]any{"space_id": "orbit", "text": "look", "file_ids": []string{a, b}}
	var first, again chat.Thread
	w.sarah.Want(201, "POST", "/api/v1/conversations", start, &first)
	w.sarah.Want(201, "POST", "/api/v1/conversations", start, &again)
	if again.ID != first.ID || said(again) != 1 {
		t.Errorf("started again: %s and %s, %d messages", first.ID, again.ID, said(again))
	}

	c := upload(t, w.sarah, "c.txt", []byte("c")).ID
	path := "/api/v1/conversations/" + first.ID + "/messages"
	more := map[string]any{"text": "more", "file_ids": []string{c}}
	w.sarah.Want(200, "POST", path, more, nil)
	w.sarah.Want(200, "POST", path, more, &again)
	if said(again) != 2 {
		t.Errorf("continued again: %d messages", said(again))
	}

	var p struct {
		Errors []struct{ Field, Message string }
	}
	refused := func(text string, want string, ids ...string) {
		t.Helper()
		p.Errors = nil
		w.sarah.Want(422, "POST", path, map[string]any{"text": text, "file_ids": ids}, &p)
		got := []string{}
		for _, e := range p.Errors {
			got = append(got, e.Field+" "+e.Message)
		}
		if !slices.Equal(got, []string{want}) {
			t.Errorf("%s %v: %v, want %s", text, ids, got, want)
		}
	}
	// Other text, or not all of the files: that is another message.
	d := upload(t, w.sarah, "d.txt", []byte("d")).ID
	refused("other words", "body.file_ids[0] sent_already", c)
	refused("look", "body.file_ids[0] sent_already", a)
	refused("more", "body.file_ids[1] sent_already", d, c)
	refused("more", "body.file_ids[0] not_there", "fil_gone")

	// To somebody else the same words and files are no repeat: they learn
	// nothing of hers, and have no such files.
	w.admin.Want(422, "POST", "/api/v1/conversations", start, &p)
	if len(p.Errors) != 1 || p.Errors[0].Message != "not_there" {
		t.Errorf("somebody else: %+v", p.Errors)
	}
	// Nor is it a repeat in another space.
	var me struct {
		User struct{ ID string }
	}
	w.sarah.Want(200, "GET", "/api/v1/auth/me", nil, &me)
	w.admin.Want(204, "PUT", "/api/v1/spaces/"+w.foreman.ID+"/members/"+me.User.ID, map[string]string{"role": "contributor"}, nil)
	p.Errors = nil
	w.sarah.Want(422, "POST", "/api/v1/conversations", map[string]any{"space_id": "foreman", "text": "look", "file_ids": []string{a, b}}, &p)
	if len(p.Errors) != 1 || p.Errors[0].Message != "sent_already" {
		t.Errorf("another space: %+v", p.Errors)
	}
}
