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

const (
	first = "-----BEGIN PRIVATE KEY-----"
	last  = "-----END PRIVATE KEY-----"
)

// What follows the first line of a key stays, unless it looks like key data.
func TestMentionedKey(t *testing.T) {
	for in, want := range map[string]string{
		"a key starts with \"" + first + "\" in a sentence.\nThe rest stays.\n": "a key starts with \"[removed]\" in a sentence.\nThe rest stays.\n",
		first:                        "[removed]",
		first + "\n":                 "[removed]\n",
		first + "\n\nThen paste it.": "[removed]\n\nThen paste it.",
		first + " is the header\n\nIt ends with a line like it.\n": "[removed] is the header\n\nIt ends with a line like it.\n",
		// Credentials after it are still found.
		first + " here\nand a token xoxb-1234567890-abc\nbye": "[removed] here\nand a token [removed]\nbye",
	} {
		if got, _ := secret.Remove([]byte(in)); string(got) != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// No part of a key that was cut off stays, however it is written.
func TestCutKey(t *testing.T) {
	a, b := strings.Repeat("MIIEvQ+Ab/", 7)[:64], strings.Repeat("kqhkiG9w0B", 7)[:64]
	const short, tiny = "Zm9vYmFyYmF6cXV4cXV1eA==", "q8Rz"
	for name, in := range map[string]string{
		"lines":             first + "\n" + a + "\n" + b + "\n" + tiny,
		"windows":           first + "\r\n" + a + "\r\n" + tiny + "\r\n",
		"encrypted":         "-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,0A1B\n\n" + a + "\n" + short,
		"indented":          "key: |\n  " + first + "\n  " + a + "\n  " + tiny,
		"quoted":            "> " + first + "\n> " + a + "\n> " + tiny,
		"in one JSON line":  `{"key":"` + first + `\n` + a + `\n` + b + `\n` + tiny,
		"joined by spaces":  first + " " + a + " " + b,
		"short on its line": first + " " + short,
		"in a log":          "10:00 " + first + "\n10:00 " + a + "\n10:00 " + b + "\n10:00 " + short,
		"log in between":    first + "\n" + a + "\nwarning: slow disk\n" + b + "\nmore: " + a,
		"narrow":            first + "\n" + a[:16] + "\n" + a[16:32] + "\n" + tiny,
		"text behind":       first + " # mine\n" + a + "\n" + tiny,
		"two":               first + "\n" + a + "\nand\n" + first + "\n" + b,
		"whole, then half":  first + "\n" + a + "\n" + last + "\nand\n" + first + "\n" + b,
	} {
		got, n := secret.Remove([]byte(in))
		if n == 0 {
			t.Errorf("%s: nothing counted", name)
		}
		for _, part := range []string{a[:16], a[16:32], b[:16], short, tiny, "0A1B\n\n" + a} {
			if strings.Contains(string(got), part) {
				t.Errorf("%s: %q is left in %q", name, part, got)
			}
		}
	}
	got, _ := secret.Remove([]byte(first + "\n" + a + "\n\nAsk Sarah for the rest.\n"))
	if string(got) != "[removed]\n\nAsk Sarah for the rest.\n" {
		t.Errorf("%q", got)
	}
}

// Many first lines without a last one cost one pass, not one for each.
func TestManyFirstLines(t *testing.T) {
	in := strings.Repeat(first+"\n", 100_000)
	if _, n := secret.Remove([]byte(in)); n != 100_000 {
		t.Errorf("%d removed", n)
	}
}

// An answer loses all that follows the first line of a key, as before.
func TestAnswerIsStrict(t *testing.T) {
	if got := secret.RemoveString("see " + first + " above\nand more"); got != "see [removed]" {
		t.Errorf("%q", got)
	}
}
