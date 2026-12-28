// Package secret finds credentials in text that people or programs wrote.
package secret

import "regexp"

var pattern = regexp.MustCompile(`(?i)\b(spaceman_(at|rt)_[\w-]{8,}|spacemate_at_[\w-]{8,}|xox[abeprs]-[\w-]{8,}|xapp-[\w-]{8,}|sk-ant-[\w-]{8,}|gh[pousr]_\w{20,}|github_pat_\w{20,}|AKIA[0-9A-Z]{16}|[0-9]{6,}:[A-Za-z0-9_-]{30,})\b|-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`)

// Removed stands where a credential was.
const Removed = "[removed]"

// Remove replaces what looks like a credential, and says how often.
func Remove(text []byte) (clean []byte, found int) {
	clean = pattern.ReplaceAllFunc(text, func([]byte) []byte {
		found++
		return []byte(Removed)
	})
	return clean, found
}

// RemoveString is Remove for a string.
func RemoveString(text string) string { return pattern.ReplaceAllString(text, Removed) }
