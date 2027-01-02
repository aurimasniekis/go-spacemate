package apptest

// What tests of releases with files need on every platform.

import (
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

// Given is a file that an agent hands over.
type Given struct{ Name, Content string }

// Finish approves a task, lets SpaceMan finish it, and hands files over for its
// requester. The background work has to run.
func (s *Server) Finish(admin *Client, up *spacemantest.Fake, task board.Task, list ...Given) board.Detail {
	s.tb.Helper()
	admin.Want(200, "POST", "/api/v1/tasks/"+task.ID+"/approval", map[string]any{"revision": task.Revision, "version": task.Version, "priority": "normal"}, nil)
	var d board.Detail
	Eventually(s.tb, "the delivery", func() bool {
		s.Board.Wake()
		admin.Want(200, "GET", "/api/v1/tasks/"+task.ID, nil, &d)
		return d.State == "in_spaceman"
	})
	up.Triage(d.Submitted.CorrelationID, "done", "", "done")
	up.Result(d.Submitted.CorrelationID, "Done.")
	return s.HandOver(admin, up, task.ID, list...)
}

// HandOver hands files over for a task that SpaceMan has, and waits until they
// are here.
func (s *Server) HandOver(admin *Client, up *spacemantest.Fake, task string, list ...Given) (d board.Detail) {
	s.tb.Helper()
	admin.Want(200, "GET", "/api/v1/tasks/"+task, nil, &d)
	want := len(d.Handed) + len(list)
	for _, f := range list {
		up.Hand(d.Submitted.CorrelationID, f.Name, f.Content, "")
	}
	s.Exec(`UPDATE deliveries SET checked_at = 0`)
	if err := s.Board.Follow(s.tb.Context()); err != nil {
		s.tb.Fatal(err)
	}
	Eventually(s.tb, "the files", func() bool {
		d = board.Detail{}
		admin.Want(200, "GET", "/api/v1/tasks/"+task, nil, &d)
		n := 0
		for _, h := range d.Handed {
			if h.File != nil {
				n++
			}
		}
		return n == want
	})
	// They arrive in any order.
	slices.SortFunc(d.Handed, func(a, b board.Handed) int { return strings.Compare(a.File.Name, b.File.Name) })
	return d
}

// Chosen are files as a release names them.
func Chosen(list []board.Handed) []board.ChosenFile {
	out := []board.ChosenFile{}
	for _, h := range list {
		out = append(out, board.ChosenFile{ID: h.File.ID, SHA256: h.File.SHA256})
	}
	return out
}

// Release releases a text with files to the place that is shown now.
func (s *Server) Release(admin *Client, status int, task, text string, after int, list []board.Handed) {
	s.tb.Helper()
	var p board.ReleasePreview
	admin.Want(200, "GET", "/api/v1/tasks/"+task+"/releases", nil, &p)
	admin.Want(status, "POST", "/api/v1/tasks/"+task+"/releases", map[string]any{"text": text, "after": after, "place": p.ID, "files": Chosen(list)}, nil)
}

// Settled waits until nothing of a task's last release is on its way. It returns
// the release, and its state with those of its files, such as "posted: failed".
func (s *Server) Settled(admin *Client, task string) (r board.Release, states string) {
	s.tb.Helper()
	Within(s.tb, 20*time.Second, "the release settles", func() bool {
		s.Exec(`UPDATE outgoing_messages SET next_attempt_at = 0 WHERE state = 'pending'`)
		var d board.Detail
		admin.Want(200, "GET", "/api/v1/tasks/"+task, nil, &d)
		r = d.Releases[len(d.Releases)-1]
		states = r.State + ":"
		for _, f := range r.Files {
			states += " " + f.State
		}
		return !strings.Contains(states, "waiting") && s.Value(`SELECT count(*) FROM outgoing_messages WHERE state IN ('pending', 'sending')`) == "0"
	})
	return r, states
}

// Decide says what a reviewer found out about a release: posted or post_again.
func (s *Server) Decide(admin *Client, status int, task, release, action string) {
	s.tb.Helper()
	var p board.ReleasePreview
	admin.Want(200, "GET", "/api/v1/tasks/"+task+"/releases", nil, &p)
	admin.Want(status, "POST", "/api/v1/tasks/"+task+"/releases/"+release, map[string]string{"action": action, "place": p.ID}, nil)
}
