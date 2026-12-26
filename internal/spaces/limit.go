package spaces

import (
	"context"
	"sync"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
)

// usage counts what API tokens did in the last hour, in memory: a restart
// forgives.
type usage struct {
	mu   sync.Mutex
	used map[string][]time.Time
}

func (u *usage) take(key string, limit int) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.used == nil {
		u.used = map[string][]time.Time{}
	}
	cut, kept := time.Now().Add(-time.Hour), []time.Time{}
	for _, t := range u.used[key] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	ok := len(kept) < limit
	if ok {
		kept = append(kept, time.Now())
	}
	u.used[key] = kept
	return ok
}

// Spend counts a proposal or question of an API token against its policy.
func (s *Service) Spend(ctx context.Context, a Actor) error {
	if a.TokenID == "" {
		return nil
	}
	p, err := clientPolicy(ctx, s.st.Read(), a.TokenID)
	if err != nil || p == nil || p.RequestsPerHour == 0 || s.usage.take(a.TokenID, p.RequestsPerHour) {
		return err
	}
	return apperr.New(apperr.CodeRateLimited, "this client may make %d requests in an hour; try again later", p.RequestsPerHour)
}
