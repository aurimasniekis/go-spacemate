package chat

import (
	"context"
	"math"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

// Candidates are the conversations the query of the list takes for a person,
// before each is checked.
func Candidates(ctx context.Context, s *Service, user string) (ids []string, err error) {
	reviewed, readable, err := s.reach(ctx, spaces.Actor{UserID: user})
	if err != nil {
		return nil, err
	}
	page, err := s.candidates(ctx, user, "", reviewed, readable, "[]", math.MaxInt64, "", 1000)
	for _, c := range page {
		ids = append(ids, c.ID)
	}
	return ids, err
}

// NextQuestion does one step of the worker that follows questions to spaces.
func NextQuestion(ctx context.Context, s *Service) (called, found bool, err error) {
	return s.nextQuestion(ctx)
}

// SetClock replaces the clock of the questions, before the workers run.
func SetClock(s *Service, now func() time.Time) { s.now = now }

// Harmless is what is left of an answer of a space.
func Harmless(text string) string { return plain(text) }
