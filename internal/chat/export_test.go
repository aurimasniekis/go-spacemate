package chat

import (
	"context"
	"math"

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
