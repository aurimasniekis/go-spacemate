// Package secret finds credentials in text that people or programs wrote.
package secret

import (
	"bytes"
	"regexp"
)

const (
	tokens = `\b(spaceman_(at|rt)_[\w-]{8,}|spacemate_at_[\w-]{8,}|xox[abeprs]-[\w-]{8,}|xapp-[\w-]{8,}|sk-ant-[\w-]{8,}|gh[pousr]_\w{20,}|github_pat_\w{20,}|AKIA[0-9A-Z]{16}|[0-9]{6,}:[A-Za-z0-9_-]{30,})\b`
	begin  = `-----BEGIN [A-Z ]*PRIVATE KEY-----`
	end    = `-----END [A-Z ]*PRIVATE KEY-----`
)

var (
	// strict takes all that follows a key's first line when its last is not there.
	strict = regexp.MustCompile(`(?i)` + tokens + `|` + begin + `[\s\S]*?(` + end + `|$)`)
	// marks finds what Remove looks at, each on its own, so that many first
	// lines without a last one cost no more than one pass.
	marks    = regexp.MustCompile(`(?i)` + tokens + `|` + begin + `|` + end)
	keyEnd   = regexp.MustCompile(`(?i)^` + end)
	keyStart = regexp.MustCompile(`(?i)^` + begin)
)

// Removed stands where a credential was.
const Removed = "[removed]"

// Remove replaces what looks like a credential in a file, and says how often.
// Of a key without its last line, only what looks like key data goes: the file
// may just mention the first one.
func Remove(text []byte) (clean []byte, found int) {
	all := marks.FindAllIndex(text, -1)
	if all == nil {
		return text, 0
	}
	ends := make([]int, len(all)) // where the key that starts at all[i] ends, or 0
	for i, next := len(all)-1, 0; i >= 0; i-- {
		switch m := text[all[i][0]:all[i][1]]; {
		case keyEnd.Match(m):
			next = all[i][1]
		case keyStart.Match(m):
			ends[i] = next
		}
	}
	clean = make([]byte, 0, len(text))
	done := 0  // text up to here is dealt with
	half := -1 // where in clean the first key without a last line goes on
	for i, m := range all {
		from, to := m[0], m[1]
		word := text[from:to]
		if from < done || keyEnd.Match(word) {
			continue
		}
		lone := keyStart.Match(word) && ends[i] == 0
		if ends[i] > 0 {
			to = ends[i]
		}
		clean = append(append(clean, text[done:from]...), Removed...)
		done, found = to, found+1
		if lone && half < 0 {
			half = len(clean)
		}
	}
	clean = append(clean, text[done:]...)
	if half >= 0 {
		clean = append(clean[:half], keyData(clean[half:])...)
	}
	return clean, found
}

// RemoveString removes credentials from a text that is about to be said. It
// takes all that follows the first line of a key.
func RemoveString(text string) string { return strict.ReplaceAllString(text, Removed) }

var (
	// lineEnd also finds the line ends of a key that is written into one line,
	// as in JSON.
	lineEnd = regexp.MustCompile(`\r?\n|(\\r)?\\n`)
	// header is a line that stands before the data of a key.
	header = regexp.MustCompile(`^(Proc-Type|DEK-Info|Comment|Version|Charset):`)
	// longRun is too long to be a word: key data, whatever stands around it.
	longRun = regexp.MustCompile(`[A-Za-z0-9+/]{32,}`)
	// onlyData is a line of key data and nothing else.
	onlyData = regexp.MustCompile(`^([A-Za-z0-9+/]+={0,2}|={1,2}[A-Za-z0-9+/]*)$`)
	// lastData is key data behind something, such as the time in a log.
	lastData = regexp.MustCompile(`[A-Za-z0-9+/]{16,}={0,2}$`)
)

// keyData takes the lines that look like key data out of what follows the first
// line of a key without a last one. Long runs go wherever they are, short ones
// only where they follow the first line or other data directly.
func keyData(rest []byte) []byte {
	out := make([]byte, 0, len(rest))
	var held, end []byte // blank and header lines not decided yet; the last line end
	together := true     // nothing but key data since the first line of the key
	cut := true          // what was written last stands for removed data
	for from, first := 0, true; from <= len(rest); first = false {
		to, next := len(rest), len(rest)+1
		if loc := lineEnd.FindIndex(rest[from:]); loc != nil {
			to, next = from+loc[0], from+loc[1]
		}
		body := rest[from:to]
		// Quotes, indents and marks of a quotation are not part of the data.
		line := bytes.Trim(body, " \t>|+-\"',;`")
		data := longRun.Match(line) || together && (lastData.Match(line) || !first && onlyData.Match(line))
		aside := len(line) == 0 || header.Match(line)
		switch {
		case first:
			if !data && !aside {
				out, cut = append(out, body...), false
			} else if !data {
				held = append(held, body...)
			}
		case data && cut: // it goes with what was removed before it
			held = held[:0]
		case data:
			out = append(append(append(out, held...), end...), Removed...)
			held, cut = held[:0], true
		case aside && together:
			held = append(append(held, end...), body...)
		default:
			out = append(append(append(out, held...), end...), body...)
			held, together, cut = held[:0], false, false
		}
		end = rest[to:min(next, len(rest))]
		from = next
	}
	return append(append(out, held...), end...)
}
