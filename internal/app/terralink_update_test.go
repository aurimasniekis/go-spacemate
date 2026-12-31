package app_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
)

// A section that Terraform manages shows a difference after an update that
// gave it new fields, once: applying it settles that and changes nothing else.
// A new secret is no field of the section, so it makes no difference.
func TestTerraLinkAfterNewSettings(t *testing.T) {
	t.Parallel()
	s := apptest.New(t)
	admin := s.Admin()
	admin.Put(200, "/api/v1/settings/spaceman", map[string]any{"url": "https://spaceman.example.com"}, nil)
	admin.Put(200, "/api/v1/settings/assistant", map[string]any{"enabled": false, "binary": "", "auth": "oauth_token", "model": "", "system_prompt": "", "timeout_seconds": 60, "max_turns": 10,
		"max_cost_usd": 1, "concurrency": 4, "max_context_chars": 60000, "max_answer_chars": 12000, "person_hourly_limit": 0, "space_hourly_limit": 0, "summarize_long_talks": true}, nil)
	client := s.WithToken(admin.Token("terralink:manage", "settings:read", "settings:manage"))
	base := "/terralink/v1/links/" + s.Link().ID() + "/resources/settings/"

	type state struct {
		Section   string  `json:"section"`
		Values    *string `json:"values"`
		Effective string  `json:"effective"`
	}
	type answer struct {
		State   state           `json:"state"`
		Private json.RawMessage `json:"private"`
	}
	// The spaceman section got a secret only.
	var fields map[string]any
	mine := `{}`
	var out answer
	client.Want(http.StatusOK, "POST", base+"read", map[string]any{"protocol": "1", "contract": s.Link().Contract(), "prior": state{Section: "spaceman", Values: &mine}}, &out)
	if err := json.Unmarshal([]byte(out.State.Effective), &fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		if strings.Contains(name, "inquiry") {
			t.Errorf("the spaceman section has %s", name)
		}
	}

	for _, section := range []string{"assistant"} {
		added := []string{"question_person_limit", "question_channel_limit", "question_total_limit", "question_approval", "question_emoji"}
		read := func(prior state, private json.RawMessage) (out answer) {
			t.Helper()
			client.Want(http.StatusOK, "POST", base+"read", map[string]any{"protocol": "1", "contract": s.Link().Contract(), "prior": prior, "private": private}, &out)
			return out
		}
		now := read(state{Section: section, Values: &mine}, nil)
		// What an earlier version stored.
		fields = nil
		if err := json.Unmarshal([]byte(now.State.Effective), &fields); err != nil {
			t.Fatal(err)
		}
		for _, name := range added {
			if _, ok := fields[name]; !ok {
				t.Fatalf("%s has no field %s", section, name)
			}
			delete(fields, name)
		}
		old, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		private, err := json.Marshal(map[string]string{"stored": string(old)})
		if err != nil {
			t.Fatal(err)
		}
		drift := read(state{Section: section, Values: &mine, Effective: string(old)}, private)
		if drift.State.Values == nil || *drift.State.Values != now.State.Effective {
			t.Errorf("%s: no difference after the update: %+v", section, drift.State)
		}
		// The read took over what is stored now, so with the values as written
		// again, as after an apply, there is none.
		settled := read(state{Section: section, Values: &mine, Effective: drift.State.Effective}, drift.Private)
		if *settled.State.Values != mine || settled.State.Effective != now.State.Effective {
			t.Errorf("%s: still a difference: %+v", section, settled.State)
		}
	}
}
