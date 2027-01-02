package slackbot_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/slackbot/slacktest"
)

// before is how many messages are there before a release: the answer, and that
// it was approved and is done.
const before = 3

// finished is a task from a thread with two files that were handed over.
func finished(t *testing.T) (*world, board.Detail) {
	t.Helper()
	w, up := asking(t)
	t.Cleanup(func() {
		if strings.Contains(w.Logs(), "/upload/") {
			t.Error("the address of an upload is in the log")
		}
	})
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Fix it", "") })
	w.slack.Mention(dev, w.msg(1, sarah, "<@UBOT> make a task of this", 0))
	w.posts(1)
	d := w.Finish(w.admin, up, w.tasks()[0], apptest.Given{Name: "a.txt", Content: "first"}, apptest.Given{Name: "b.txt", Content: "second"})
	w.posts(before)
	return w, d
}

// shared are the contents of what was posted for releases; a
// text is "text".
func (w *world) shared() (out []string) {
	for _, p := range w.slack.Posts()[before:] {
		if len(p.Files) == 0 {
			out = append(out, "text")
			continue
		}
		list := []string{}
		for _, f := range p.Files {
			list = append(list, w.slack.Content(f.ID))
		}
		out = append(out, strings.Join(list, " "))
	}
	return out
}

func TestReleaseFiles(t *testing.T) {
	t.Parallel()
	w, d := finished(t)
	w.Release(w.admin, 200, d.ID, "See the files.", 0, d.Handed)
	if _, s := w.Settled(w.admin, d.ID); s != "posted: posted posted" {
		t.Errorf("it is %s", s)
	}
	if got := w.shared(); !slices.Equal(got, []string{"text", "first second"}) {
		t.Errorf("posted %q", got)
	}
	for _, p := range w.slack.Posts()[before:] {
		if p.Channel != dev || p.Thread != w.ts(1) {
			t.Errorf("posted to %s %s", p.Channel, p.Thread)
		}
	}
	if f := w.slack.Posts()[before+1].Files; f[0].Name != "a.txt" || f[1].Name != "b.txt" {
		t.Errorf("they are called %+v", f)
	}
}

// The answer to a step is lost. An upload is done again, which nobody sees; a
// message is not.
func TestReleaseFilesAnswerLost(t *testing.T) {
	t.Parallel()
	w, d := finished(t)
	n := 0
	for call, want := range map[string]string{
		"files.getUploadURLExternal":   "posted: posted posted",
		"upload":                       "posted: posted posted",
		"files.completeUploadExternal": "posted: unclear unclear",
	} {
		t.Run(call, func(t *testing.T) { //nolint:paralleltest // one after the other on one task
			before := len(w.shared())
			w.slack.Lose(call)
			w.Release(w.admin, 200, d.ID, "See the files.", n, d.Handed)
			n++
			r, s := w.Settled(w.admin, d.ID)
			if s != want {
				t.Errorf("it is %s, not %s", s, want)
			}
			if got := w.shared()[before:]; !slices.Equal(got, []string{"text", "first second"}) {
				t.Errorf("posted %q", got)
			}
			if !strings.Contains(want, "unclear") {
				return
			}
			w.Decide(w.admin, 200, d.ID, r.ID, "posted")
			if _, s := w.Settled(w.admin, d.ID); s != "posted: posted posted" || len(w.shared()) != before+2 {
				t.Errorf("then it is %s, posted %q", s, w.shared())
			}
		})
	}
}

// Slack refuses files. The text is there, and each file had its chance.
func TestReleaseFilesRefused(t *testing.T) {
	t.Parallel()
	w, d := finished(t)
	n := 0
	for reason, why := range map[string]string{
		"missing_scope":               "files:write",
		"file_type_not_allowed":       "files of this type",
		"storage_limit_reached":       "no room",
		"file_upload_size_restricted": "larger",
		"something_new":               "something_new",
	} {
		t.Run(reason, func(t *testing.T) { //nolint:paralleltest // one after the other on one task
			posts := len(w.slack.Posts())
			call := "files.completeUploadExternal"
			if reason == "missing_scope" {
				call = "files.getUploadURLExternal"
			}
			w.slack.Fail(call, reason)
			w.Release(w.admin, 200, d.ID, "See the files.", n, d.Handed)
			n++
			r, s := w.Settled(w.admin, d.ID)
			if s != "posted: failed failed" || !strings.Contains(r.Files[0].Reason, why) {
				t.Errorf("it is %s, %+v", s, r.Files)
			}
			apptest.Eventually(t, "the line", func() bool { return len(w.slack.Posts()) == posts+2 })
			if p := w.slack.Posts()[posts+1]; !strings.Contains(p.Text, "2 files") || strings.Contains(p.Text, "a.txt") {
				t.Errorf("the thread hears %q", p.Text)
			}
			w.slack.Fail(call, "")
			w.Decide(w.admin, 200, d.ID, r.ID, "post_again")
			if _, s := w.Settled(w.admin, d.ID); s != "posted: posted posted" {
				t.Errorf("posted again it is %s", s)
			}
		})
	}
}

// Slack documents that an internal error may have partly succeeded.
func TestReleaseFilesInternalError(t *testing.T) {
	t.Parallel()
	w, d := finished(t)
	w.slack.Fail("files.completeUploadExternal", "internal_error")
	w.Release(w.admin, 200, d.ID, "See the files.", 0, d.Handed)
	if _, s := w.Settled(w.admin, d.ID); s != "posted: unclear unclear" || w.slack.Calls("files.completeUploadExternal") != 1 {
		t.Errorf("it is %s", s)
	}
}

// Without the permission the reviewer hears it before, and a text goes.
func TestReleaseFilesWithoutScope(t *testing.T) {
	t.Parallel()
	w, d := finished(t)
	w.slack.Scopes = strings.ReplaceAll(w.slack.Scopes, ",files:write", "")
	for _, on := range []bool{false, true} { // connects again
		w.admin.Put(200, "/api/v1/settings/slack", map[string]any{"enabled": on}, nil)
	}
	apptest.Eventually(t, "the missing permission", func() bool {
		return slices.Contains(w.Slack.Status().Missing, "files:write") && w.Slack.Status().State == "connected" && w.slack.Connected()
	})
	var p board.ReleasePreview
	w.admin.Want(200, "GET", "/api/v1/tasks/"+d.ID+"/releases", nil, &p)
	if len(p.Files) != 2 || !strings.Contains(p.Files[0].Reason, "files:write") {
		t.Errorf("the preview is %+v", p)
	}
	w.Release(w.admin, 409, d.ID, "It works.", 0, d.Handed)
	w.Release(w.admin, 200, d.ID, "It works.", 0, nil)
	if _, s := w.Settled(w.admin, d.ID); s != "posted:" || !slices.Equal(w.shared(), []string{"text"}) {
		t.Errorf("it is %s, posted %q", s, w.shared())
	}
}

// A command answers in a direct message, whose address Slack says only then.
func TestReleaseFilesInDirectMessage(t *testing.T) {
	t.Parallel()
	w, up := asking(t)
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Fix it", "") })
	w.slack.Message("D1", "im", slacktest.Msg{User: sarah, Text: "task Fix it", TS: w.ts(1)})
	w.posts(1)
	d := w.Finish(w.admin, up, w.tasks()[0], apptest.Given{Name: "a.txt", Content: "first"})
	w.posts(before)
	w.Exec(`UPDATE invocations SET request = json_set(request, '$.to.channel_id', ?)`, sarah)
	w.Release(w.admin, 200, d.ID, "See the file.", 0, d.Handed)
	r, s := w.Settled(w.admin, d.ID)
	if s != "posted: posted" {
		t.Fatalf("it is %s, %+v", s, r)
	}
	if p := w.slack.Posts()[before:]; p[0].Channel != sarah || p[1].Channel != "D"+strings.TrimPrefix(sarah, "U") {
		t.Errorf("posted %+v", p)
	}
}

// A slash command answers in a direct message that is known by its person until
// something is said there. Files also go there when no text goes before them.
func TestReleaseFilesAfterACommand(t *testing.T) {
	t.Parallel()
	w, up := asking(t)
	w.brain.Think(func(t *apptest.Turn) string { return t.Propose("Fix it", "") })
	w.slack.Slash(dev, sarah, "task Fix it")
	w.posts(1)
	d := w.Finish(w.admin, up, w.tasks()[0], apptest.Given{Name: "a.txt", Content: "first"})
	w.posts(before)
	direct := func(when string, posts int) {
		t.Helper()
		if p := w.slack.Posts(); len(p) != posts || len(p[posts-1].Files) != 1 || p[posts-1].Channel != "D"+strings.TrimPrefix(sarah, "U") {
			t.Errorf("%s: posted %+v", when, p)
		}
	}
	// The file is refused: the text and the line about it are there.
	w.slack.Fail("files.completeUploadExternal", "file_type_not_allowed")
	w.Release(w.admin, 200, d.ID, "See the file.", 0, d.Handed)
	r, s := w.Settled(w.admin, d.ID)
	if s != "posted: failed" {
		t.Fatalf("it is %s, %+v", s, r)
	}
	w.posts(before + 2)
	w.slack.Fail("files.completeUploadExternal", "")
	w.Decide(w.admin, 200, d.ID, r.ID, "post_again")
	if r, s := w.Settled(w.admin, d.ID); s != "posted: posted" {
		t.Fatalf("posted again it is %s, %+v", s, r.Files)
	}
	direct("posted again", before+3)
	// The answer to the text is lost, and a reviewer saw it there.
	w.slack.Lose("chat.postMessage")
	w.Release(w.admin, 200, d.ID, "Once more.", 1, d.Handed)
	r, s = w.Settled(w.admin, d.ID)
	if s != "unclear: failed" {
		t.Fatalf("it is %s, %+v", s, r)
	}
	w.Decide(w.admin, 200, d.ID, r.ID, "posted")
	w.Settled(w.admin, d.ID)
	w.Decide(w.admin, 200, d.ID, r.ID, "post_again")
	if r, s := w.Settled(w.admin, d.ID); s != "posted: posted" {
		t.Fatalf("after the decision it is %s, %+v", s, r.Files)
	}
	direct("confirmed as posted", before+5)
}
