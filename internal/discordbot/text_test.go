package discordbot

import (
	"strings"
	"testing"
)

func TestFormat(t *testing.T) {
	for in, want := range map[string]string{
		"# One\n#### Four ####\n**b**":                                  "# One\n**Four**\n**b**",
		"```\n#### code\n```":                                           "```\n#### code\n```",
		"@everyone @HERE <@1> <@&2> <#3> </task:4>":                     "@" + gap + "everyone @" + gap + "HERE <" + gap + "@1> <" + gap + "@&2> <" + gap + "#3> <" + gap + "/task:4>",
		"`<div></div>` a < b, me@example.com, [x](https://example.com)": "`<div></div>` a < b, me@example.com, [x](https://example.com)",
	} {
		if got := format(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestSplit(t *testing.T) {
	long := strings.Repeat("x", 45)
	for name, c := range map[string]struct {
		in   string
		most int
		want []string
	}{
		"short":             {"one", 8, []string{"one"}},
		"paragraphs":        {"first part of it\n\nsecond\nline\n\nthird paragraph here", 8, []string{"first part of it\n\nsecond\nline", "third paragraph here"}},
		"words":             {"one two three four five six seven eight nine", 8, []string{"one two three four five six seven", "eight nine"}},
		"no space":          {long, 8, []string{strings.Repeat("x", 36), strings.Repeat("x", 9)}},
		"code":              {"```go\naaaaaaaaaa\n  bbbbbbbbbb\ncccccccccc\ndddddddddd\n```\nend", 8, []string{"```go\naaaaaaaaaa\n  bbbbbbbbbb\n```", "```go\ncccccccccc\ndddddddddd\n```\nend"}},
		"code that ends":    {"```\naaaaaaaaaaaaaaa\nbbbbbbbbbbbbbbb\n```\nend of the text", 8, []string{"```\naaaaaaaaaaaaaaa\nbbbbbbbbbbbbbbb\n```", "end of the text"}},
		"code that begins":  {"some words come first\n```\naaaaaaaaaaaaaaaaaaaa\n```", 8, []string{"some words come first", "```\naaaaaaaaaaaaaaaaaaaa\n```"}},
		"a quoted line":     {"> " + long, 8, []string{"> " + strings.Repeat("x", 34), "> " + strings.Repeat("x", 11)}},
		"two units a sign":  {strings.Repeat("😀", 25), 8, []string{strings.Repeat("😀", 18), strings.Repeat("😀", 7)}},
		"too long, and cut": {strings.Repeat("a ", 60), 2, nil},
	} {
		got := split(c.in, 40, c.most)
		if c.want != nil && strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		if len(got) > c.most {
			t.Errorf("%s: %d parts", name, len(got))
		}
		for _, p := range got {
			if units(p) > 40 || opened(p) != "" {
				t.Errorf("%s: %q has %d units", name, p, units(p))
			}
		}
		if c.want == nil && !strings.HasSuffix(got[len(got)-1], "(cut: too long for Discord)") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func FuzzSplit(f *testing.F) {
	f.Add("a\n\n```go\nb\n```\nc")
	f.Add(strings.Repeat("```\n", 40))
	f.Fuzz(func(t *testing.T, in string) {
		parts := split(format(in), 100, 8)
		if len(parts) > 8 {
			t.Errorf("%d parts", len(parts))
		}
		for _, p := range parts {
			if units(p) > 100 {
				t.Errorf("%q has %d units", p, units(p))
			}
		}
	})
}
