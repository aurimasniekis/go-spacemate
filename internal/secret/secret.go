// Package secret finds credentials in text that people or programs wrote.
package secret

import (
	"bytes"
	"regexp"
)

const (
	tokens = `\b(spaceman_(at|rt)_[\w-]{8,}|spacemate_at_[\w-]{8,}|xox[abeprs]-[\w-]{8,}|xapp-[\w-]{8,}|sk-ant-[\w-]{8,}|gh[pousr]_\w{20,}|github_pat_\w{20,}|AKIA[0-9A-Z]{16}|[0-9]{6,}:[A-Za-z0-9_-]{30,}|(?-i:[MNO])[\w-]{23,27}\.[\w-]{6}\.[\w-]{27,})\b`
	// The words of these lines may have something else than spaces between them,
	// as in an address, where a space is %20.
	begin = `-----BEGIN[^-\r\n]*PRIVATE[^-\r\n]{1,6}KEY[^-\r\n]{0,12}-----`
	end   = `-----END[^-\r\n]*PRIVATE[^-\r\n]{1,6}KEY[^-\r\n]{0,12}-----`
)

var (
	// strict takes all that follows a key's first line when its last is not there.
	strict = regexp.MustCompile(`(?i)` + tokens + `|` + begin + `[\s\S]*?(` + end + `|$)`)
	marks  = regexp.MustCompile(`(?i)` + tokens + `|` + begin + `|` + end)
	key    = regexp.MustCompile(`(?i)` + begin + `|` + end)
)

// Removed stands where a credential was. It is shorter than every credential.
const Removed = "[removed]"

// Remove replaces what looks like a credential in a file, and says how often.
// It works within text, which must not be used afterwards, so that a large file
// needs no second copy.
//
// A key without its last line may be cut off, or its first line may only be
// mentioned. When something that looks like key data follows that line closely,
// everything up to the end of the text goes, however the key is written.
// Otherwise only the line goes; sure is false when a part of a key may be left.
func Remove(text []byte) (clean []byte, found int, sure bool) {
	sure = true
	kept := 0 // text[:kept] is what stays of text[:done]
	done := 0
	keep := func(to int) {
		if kept < done {
			copy(text[kept:], text[done:to])
		}
		kept, done = kept+to-done, to
	}
	for {
		// A credential ends where a word ends, so what follows can be looked
		// at on its own.
		m := marks.FindIndex(text[done:])
		if m == nil {
			break
		}
		from, to := done+m[0], done+m[1]
		switch {
		case bytes.HasPrefix(text[from:], []byte("-----E")) || bytes.HasPrefix(text[from:], []byte("-----e")):
			sure = false // the start of the key may be missing
			keep(to)
			continue
		case text[from] == '-':
			// Every first line counts anew.
			rest := text[to:]
			next := key.FindIndex(rest)
			if next != nil && rest[next[0]+len("-----")]|0x20 == 'e' {
				to += next[1]
				break
			}
			if next != nil {
				rest = rest[:next[0]]
			}
			// The data of another kind of block is not that of this key.
			if other := bytes.Index(rest, []byte("-----BEGIN ")); other >= 0 {
				rest = rest[:other]
			}
			switch keyData(rest) {
			case likely:
				to = len(text)
			case possible:
				sure = false
			}
		}
		keep(from)
		kept, done, found = kept+copy(text[kept:], Removed), to, found+1
	}
	keep(len(text))
	return text[:kept], found, sure
}

// RemoveString removes credentials from a text that is about to be said. It
// takes all that follows the first line of a key.
func RemoveString(text string) string { return strict.ReplaceAllString(text, Removed) }
