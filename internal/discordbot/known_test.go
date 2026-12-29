package discordbot

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestKnownIsLimited(t *testing.T) {
	m := map[string]known[int]{}
	for i := range maxKnown + 10 {
		remember(m, strconv.Itoa(i), known[int]{v: i, ok: true})
	}
	last := strconv.Itoa(maxKnown + 9)
	if len(m) != maxKnown || m[last].v != maxKnown+9 {
		t.Errorf("%d known", len(m))
	}
}

func TestTitleUnits(t *testing.T) {
	for _, in := range []string{strings.Repeat("😀", 90), "x" + strings.Repeat("😀", 90), strings.Repeat("é", 200)} {
		got := title(in)
		if units(got) > 81 || !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) || !strings.HasSuffix(got, "…") {
			t.Errorf("%q: %d units", got, units(got))
		}
	}
}
