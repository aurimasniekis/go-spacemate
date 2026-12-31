package slackbot

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// The manifest asks for exactly the permissions the bot checks for.
func TestManifest(t *testing.T) {
	b, err := os.ReadFile("../../deploy/slack-app-manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, scopes, _ := strings.Cut(string(b), "    bot:\n")
	scopes, _, _ = strings.Cut(scopes, "settings:")
	got := strings.Fields(strings.ReplaceAll(scopes, "- ", ""))
	want := slices.Sorted(slices.Values(append(slices.Clone(Scopes), EmailScope)))
	if !slices.Equal(got, want) {
		t.Errorf("the manifest has %v, the bot needs %v", got, want)
	}
	for _, s := range []string{"command: " + Command + "\n", "callback_id: " + Shortcut + "\n", "- app_mention\n", "- message.im\n", "- reaction_added\n", "socket_mode_enabled: true"} {
		if !strings.Contains(string(b), s) {
			t.Errorf("the manifest lacks %q", s)
		}
	}
	if strings.Contains(string(b), "- message.channels") {
		t.Error("the bot must not hear every message of a channel")
	}
}
