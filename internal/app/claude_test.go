package app_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/claude/dist"

	"github.com/aurimasniekis/go-spacemate/internal/app"
	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/config"
)

// The server starts and works whatever is wrong with Claude Code; only the
// assistant says so.
func TestWithoutClaudeCode(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ dir, want string }{
		"no network":      {filepath.Join(t.TempDir(), "claude"), "release host cannot be reached"},
		"not a directory": {file, "SPACEMATE_CLAUDE_DIR or the download is not usable"},
	} {
		t.Run(name, func(t *testing.T) {
			s := apptest.NewWith(t, func(o *app.Options) {
				// Nothing listens there.
				o.Claude = []dist.Option{dist.WithBaseURL("https://127.0.0.1:1")}
			}, func(cfg *config.Config) { cfg.Claude.Dir = c.dir })
			s.Work()
			admin := s.Admin()
			admin.Put(200, "/api/v1/settings/assistant", map[string]any{"enabled": true, "binary": "", "auth": "host_login", "model": "", "system_prompt": "", "timeout_seconds": 60, "max_turns": 10, "max_cost_usd": 1, "concurrency": 4,
				"max_context_chars": 60000, "max_answer_chars": 12000, "person_hourly_limit": 0, "space_hourly_limit": 0, "summarize_long_talks": true}, nil)
			var out struct {
				OK      bool
				Message string
			}
			admin.Want(http.StatusOK, "POST", "/api/v1/assistant/test", nil, &out)
			if out.OK || !strings.Contains(out.Message, c.want) {
				t.Errorf("try it: %+v", out)
			}
			admin.Want(http.StatusOK, "GET", "/api/v1/spaces", nil, nil)
			apptest.Eventually(t, "the log", func() bool { return strings.Contains(s.Logs(), "could not be downloaded; trying again") })
		})
	}
}
