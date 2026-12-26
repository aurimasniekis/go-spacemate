package slackbot

import (
	"context"
	"regexp"
	"strings"
)

var (
	refRE     = regexp.MustCompile(`<([^<>]*)>`)
	linkRE    = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^\s()<>|]+)\)`)
	boldRE    = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	headingRE = regexp.MustCompile(`^#{1,6} +(.+?) *#*$`)
	itemRE    = regexp.MustCompile(`^( *)[-*] +`)
)

// read turns Slack's text into what a person sees: names for mentions, and
// links in Markdown.
func (b *Bot) read(ctx context.Context, c *connected, text string) string {
	text = refRE.ReplaceAllStringFunc(text, func(m string) string {
		ref, label, _ := strings.Cut(m[1:len(m)-1], "|")
		switch {
		case ref == "":
			return m
		case ref == "@"+c.user:
			return "@SpaceMate"
		case strings.HasPrefix(ref, "@"):
			return "@" + b.person(ctx, c, ref[1:], "").name
		case strings.HasPrefix(ref, "#"):
			if label == "" {
				label = ref[1:]
			}
			return "#" + label
		case strings.HasPrefix(ref, "!"):
			name, _, _ := strings.Cut(ref[1:], "^")
			if label != "" {
				return label
			}
			return "@" + name
		case label != "" && label != ref:
			return "[" + label + "](" + ref + ")"
		}
		return ref
	})
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(text)
}

// format turns Markdown into Slack's own markup. The text is escaped first,
// so nothing in it can become a mention.
func format(markdown string) string {
	text := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(markdown)
	code := false
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			if code = !code; code {
				lines[i] = "```" // Slack would show the language
			}
			continue
		}
		if code {
			continue
		}
		if strings.HasPrefix(l, "&gt; ") {
			l = ">" + l[4:]
		}
		if m := headingRE.FindStringSubmatch(l); m != nil {
			l = "*" + strings.ReplaceAll(m[1], "**", "") + "*"
		}
		l = itemRE.ReplaceAllString(l, "$1• ")
		// Inline code stays as it is.
		parts := strings.Split(l, "`")
		for j := range parts {
			if j%2 == 0 {
				parts[j] = boldRE.ReplaceAllString(linkRE.ReplaceAllString(parts[j], "<$2|$1>"), "*$1*")
			}
		}
		lines[i] = strings.Join(parts, "`")
	}
	return strings.Join(lines, "\n")
}
