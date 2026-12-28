package secret_test

import (
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
)

func TestRemove(t *testing.T) {
	long := strings.Repeat("a1", 20)
	for name, in := range map[string]string{
		"slack": "xoxb-" + long, "claude": "sk-ant-" + long, "github": "ghp_" + long, "telegram": "123456789:" + long, "spacemate": "spacemate_at_" + long,
		"key": "-----BEGIN PRIVATE KEY-----\n" + long + "\n-----END PRIVATE KEY-----", "half a key": "-----BEGIN RSA PRIVATE KEY-----\n" + long,
	} {
		if got, n := secret.Remove([]byte("before " + in)); n != 1 || string(got) != "before "+secret.Removed {
			t.Errorf("%s: %d, %q", name, n, got)
		}
		if got := secret.RemoveString("before " + in); got != "before "+secret.Removed {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got, n := secret.Remove([]byte("ORB-42 costs 12:30")); n != 0 || string(got) != "ORB-42 costs 12:30" {
		t.Errorf("%d, %q", n, got)
	}
}
