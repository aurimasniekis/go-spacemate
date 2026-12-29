package secret_test

import (
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
)

func TestRemove(t *testing.T) {
	long := strings.Repeat("a1", 20)
	for name, in := range map[string]string{
		"slack": "xoxb-" + long, "claude": "sk-ant-" + long, "github": "ghp_" + long, "telegram": "123456789:" + long, "discord": "M" + long[:25] + "." + long[:6] + "." + long, "spacemate": "spacemate_at_" + long,
		"key": "-----BEGIN PRIVATE KEY-----\n" + long + "\n-----END PRIVATE KEY-----", "half a key": "-----BEGIN RSA PRIVATE KEY-----\n" + long,
	} {
		if got, n, sure := secret.Remove([]byte("before " + in)); n != 1 || !sure || string(got) != "before "+secret.Removed {
			t.Errorf("%s: %d, %q", name, n, got)
		}
		if got := secret.RemoveString("before " + in); got != "before "+secret.Removed {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got, n, sure := secret.Remove([]byte("ORB-42 costs 12:30")); n != 0 || !sure || string(got) != "ORB-42 costs 12:30" {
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
		if got, _, sure := secret.Remove([]byte(in)); string(got) != want || !sure {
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
		"JSON of PHP":       `{"key":"` + first + `\nT\/f1FpdXWf65WeX0uCcOkWN+SaTYOOy9sKbm8GqIxzXPC3da3hCEXMsIkm07EWN\n` + a,
		"mentioned before":  "It starts with " + first + ".\n" + first + "\n" + a + "\n" + b[:28],
		"mentioned, narrow": "It starts with " + first + ".\n" + first + "\nq8Rz\n" + a[:30] + "\n" + b[:30] + "\n" + a[30:60],
		"narrow, then log":  first + "\n" + a[:30] + "\n" + b[:30] + "\n" + a[30:60] + "\n10:00 slow disk\n" + b[30:60] + "\n" + a[:30],
		"two":               first + "\n" + a + "\nand\n" + first + "\n" + b,
		"whole, then half":  first + "\n" + a + "\n" + last + "\nand\n" + first + "\n" + b,
	} {
		got, n, _ := secret.Remove([]byte(in))
		if n == 0 {
			t.Errorf("%s: nothing counted", name)
		}
		for _, part := range []string{a[:16], a[16:32], a[30:46], b[:16], b[30:46], "T\\/f1", "f1FpdXWf65We", short, tiny, "0A1B\n\n" + a} {
			if strings.Contains(string(got), part) {
				t.Errorf("%s: %q is left in %q", name, part, got)
			}
		}
	}
}

// data is random key data.
func data(r *rand.Rand, n int) string {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[r.IntN(len(letters))]
	}
	return string(b)
}

// each writes every line between before and after; %d is its number.
func each(before, after string) func([]string) string {
	return func(lines []string) string {
		out := ""
		for i, l := range lines {
			out += strings.ReplaceAll(before, "%d", strconv.Itoa(i+1)) + l + after
		}
		return out
	}
}

func joined(by string, pairs ...string) func([]string) string {
	return func(lines []string) string { return strings.NewReplacer(pairs...).Replace(strings.Join(lines, by)) }
}

// notations are ways to write the lines of a key, the first one included.
var notations = map[string]func([]string) string{
	"lines": each("", "\n"), "windows": each("", "\r\n"), "old Mac": each("", "\r"), "one line": each("", ""), "spaces": each("", " "),
	"tabs": each("\t", "\n"), "hash": each("# ", "\n"), "slashes": each("// ", "\n"), "star": each(" * ", "\n"), "quotation": each("> ", "\n"), "diff": each("-", "\n"),
	"numbers": each("%d ", "\n"), "numbers and bar": each(" %d | ", "\n"), "array": each("  \"", "\",\n"), "joined source": each("\"", "\\n\" +\n"), "shell": each("", " \\\n"),
	"log": each("2026-12-28T10:00:0%dZ INFO app: ", "\n"), "log without a break": each("[%d] ", " "), "XML": each("<line>", "</line>\n"), "colours": each("\x1b[32m", "\x1b[0m\n"),
	"JSON":         joined("\\n"),
	"JSON of PHP":  joined("\\n", "/", "\\/"),
	"JSON in JSON": joined("\\\\n", "/", "\\\\\\/"),
	"code points":  joined("\\"+"u000a", "/", "\\"+"u002f", "+", "\\"+"u002b"),
	"address":      joined("%0A", "/", "%2F", "+", "%2B", " ", "%20"),
	"form":         joined("%0D%0A", "/", "%2F", "+", "%2B", " ", "+"),
	"HTML":         joined("<br>", "/", "&#47;", "+", "&#43;"),
	"log line after the third": func(lines []string) string {
		return strings.Join(slices.Insert(slices.Clone(lines), min(4, len(lines)), "10:00:00 warning: the disk is slow"), "\n")
	},
	"mentioned before": func(lines []string) string {
		return "A key starts with " + first + " and is secret.\nThis is one:\n" + strings.Join(lines, "\n")
	},
}

// Whatever a cut-off key looks like, no part of it stays in a text that is
// said to be clean.
func TestCutKeyInAnyNotation(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	rounds := 5
	if n, err := strconv.Atoi(os.Getenv("CUT_KEY_ROUNDS")); err == nil {
		rounds = n
	}
	for _, name := range slices.Sorted(maps.Keys(notations)) {
		for _, width := range []int{4, 10, 16, 20, 30, 64, 76} {
			left, unsure := 0, 0
			for range rounds {
				size := 16 + r.IntN(1500) // cut off anywhere; less may look like a word
				rest := data(r, size)
				lines := []string{first}
				for rest != "" {
					n := min(width, len(rest))
					lines, rest = append(lines, rest[:n]), rest[n:]
				}
				got, _, sure := secret.Remove([]byte("before\n" + notations[name](lines)))
				after := strings.TrimPrefix(strings.ReplaceAll(string(got), secret.Removed, ""), "before")
				dirty := slices.ContainsFunc(lines[1:], func(l string) bool { return len(l) >= 4 && strings.Contains(after, l) })
				if dirty && sure {
					t.Errorf("%s, lines of %d, %d in all: said to be clean: %q", name, width, size, got)
				}
				if dirty {
					left++
				}
				if !sure {
					unsure++
				}
			}
			if left+unsure > 0 {
				t.Logf("%s, lines of %d: %d left, %d not sure, of %d", name, width, left, unsure, rounds)
			}
		}
	}
}

// A first line that is only mentioned takes nothing with it, whatever else the
// text has. sure is what is said about it.
func TestMentionAndMore(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	prose := strings.Repeat("The server reads the file when it starts, and says so in its log.\n", 10)
	for name, c := range map[string]struct {
		rest string
		sure bool
	}{
		"prose":              {prose, true},
		"hash":               {" and has the hash 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08.\n" + prose, false},
		"names":              {" is found by x509.ParsePKCS8PrivateKey in /usr/local/share/app2/lib/keys.\n" + prose, false},
		"certificate":        {" comes before:\n-----BEGIN CERTIFICATE-----\n" + data(r, 64) + "\n-----END CERTIFICATE-----\n" + prose, true},
		"data far behind":    {".\n" + prose + data(r, 64) + "\n" + prose, false},
		"an example cut off": {"\n...\n" + prose, true},
	} {
		if got, n, sure := secret.Remove([]byte("See " + first + c.rest)); string(got) != "See "+secret.Removed+c.rest || n != 1 || sure != c.sure {
			t.Errorf("%s: %d, sure %v, %q", name, n, sure, got)
		}
	}
	// One word that is not written like one does not say that a key was cut off,
	// but it may be the little that is left of one.
	for _, word := range []string{"myVar=1", "loadKey();", "GitHub", "keyData:"} {
		rest := "\n" + word + "\n" + prose
		if got, n, sure := secret.Remove([]byte("See " + first + rest)); string(got) != "See "+secret.Removed+rest || n != 1 || sure {
			t.Errorf("%s: %d, sure %v, %q", word, n, sure, got)
		}
	}
	// The other end of a key, whose first line is missing.
	if got, n, sure := secret.Remove([]byte("q8Rz\n" + last + "\n")); n != 0 || sure || string(got) != "q8Rz\n"+last+"\n" {
		t.Errorf("%d, sure %v, %q", n, sure, got)
	}
}

// A large text is cleaned where it is, without a copy.
func TestInPlace(t *testing.T) {
	in := []byte("a xoxb-1234567890 b " + first + "\nx\n" + last + " c xapp-12345678 d")
	got, n, _ := secret.Remove(in)
	if want := "a [removed] b [removed] c [removed] d"; n != 3 || string(got) != want || &got[0] != &in[0] {
		t.Errorf("%d, %q", n, got)
	}
}

// Many first lines without a last one cost one pass, not one for each.
func TestManyFirstLines(t *testing.T) {
	in := strings.Repeat(first+"\n", 100_000)
	if _, n, _ := secret.Remove([]byte(in)); n != 100_000 {
		t.Errorf("%d removed", n)
	}
}

// An answer loses all that follows the first line of a key, as before.
func TestAnswerIsStrict(t *testing.T) {
	if got := secret.RemoveString("see " + first + " above\nand more"); got != "see [removed]" {
		t.Errorf("%q", got)
	}
}
