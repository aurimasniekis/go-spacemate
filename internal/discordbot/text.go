package discordbot

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/aurimasniekis/go-spacemate/internal/discord"
)

const (
	fence    = "```"
	untitled = "SpaceMate"
	// gap is a zero width space. It keeps a text from being a mention.
	gap = "\xe2\x80\x8b"
)

var (
	refRE      = regexp.MustCompile(`<(@[!&]?|#|a?:\w+:|t:|/[^:<>\n]+:)(-?\d+)(:[a-zA-Z])?>`)
	headingRE  = regexp.MustCompile(`^#{4,6} +(.+?) *#*$`)
	everyoneRE = regexp.MustCompile(`(?i)@(everyone|here)`)
	mentionRE  = regexp.MustCompile(`<(@|#|/[^:<>\n]+:\d)`)
)

// text is what a person sees of a message whose own text is content.
func (b *Bot) text(c *connected, m discord.Message, content string, at place) string {
	out := b.read(c, m.GuildID, m.Mentions, content, at)
	for _, f := range m.Forwarded {
		said := b.read(c, "", f.Message.Mentions, f.Message.Content, at)
		if said == "" && len(f.Message.Attachments) > 0 {
			said = "(only files)"
		}
		if said != "" {
			out += "\nForwarded: " + said
		}
	}
	return strings.TrimSpace(out)
}

// read turns Discord's text into what a person sees: names for mentions. Only
// what is already known has a name: anybody can write any number into a
// message, and each question would hold up all other events.
func (b *Bot) read(c *connected, guild string, people []discord.User, text string, at place) string {
	return refRE.ReplaceAllStringFunc(text, func(mark string) string {
		m := refRE.FindStringSubmatch(mark)
		kind, id := m[1], m[2]
		switch {
		case kind == "@" || kind == "@!":
			if id == c.bot {
				return "@SpaceMate"
			}
			for _, u := range people {
				if u.ID == id {
					return "@" + u.Name()
				}
			}
			return "@" + id
		case kind == "@&":
			if g, ok := seen(b, func() map[string]known[discord.Guild] { return b.guilds }, guild); ok {
				for _, r := range g.Roles {
					if r.ID == id {
						return "@" + r.Name
					}
				}
			}
			return "@role"
		case kind == "#":
			return b.named(at, id)
		case kind == "t:":
			if n, err := strconv.ParseInt(id, 10, 64); err == nil {
				return time.Unix(n, 0).UTC().Format("2006-01-02 15:04 MST")
			}
			return mark
		case kind[0] == '/':
			return strings.TrimSuffix(kind, ":")
		}
		return strings.TrimPrefix(kind, "a") // an emoji
	})
}

// title is the name of the thread a request starts.
func title(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "(only") {
		return untitled
	}
	if units(line) > 80 { // Discord takes 100, and may count like this
		line = strings.TrimSpace(start(line, 80)) + "…"
	}
	return line
}

// format turns Markdown into what Discord shows, which is nearly the same.
// Nothing in it can look like a mention.
func format(markdown string) string {
	text := mentionRE.ReplaceAllString(markdown, "<"+gap+"$1")
	text = everyoneRE.ReplaceAllString(text, "@"+gap+"$1")
	lines, open := strings.Split(text, "\n"), ""
	for i, l := range lines {
		if open = after(open, l); open != "" {
			continue
		}
		if m := headingRE.FindStringSubmatch(l); m != nil { // Discord knows three sizes
			lines[i] = "**" + strings.ReplaceAll(m[1], "**", "") + "**"
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// mention puts a mention in front of a text. What only works at the start of a
// line stays there.
func mention(user, text string) string {
	sep := " "
	for _, p := range []string{"#", fence, ">", "- ", "* ", "1. "} {
		if strings.HasPrefix(text, p) {
			sep = "\n"
		}
	}
	return "<@" + user + ">" + sep + text
}

// after says which code block is open after a line, by the line that opened it.
func after(open, line string) string {
	line = strings.TrimSpace(line)
	switch {
	case open != "":
		if strings.Contains(line, fence) {
			return ""
		}
		return open
	case strings.HasPrefix(line, fence) && !strings.Contains(line[len(fence):], fence):
		if len(line) > 30 {
			return fence
		}
		return line
	}
	return ""
}

func opened(text string) (open string) {
	for l := range strings.Lines(text) {
		open = after(open, l)
	}
	return open
}

func units(s string) int { return len(utf16.Encode([]rune(s))) }

// start returns as much of the beginning of s as has at most n UTF-16 units.
func start(s string, n int) string {
	for i, r := range s {
		if n -= utf16.RuneLen(r); n < 0 {
			return s[:i]
		}
	}
	return s
}

// split cuts a text into at most most parts of at most limit UTF-16 units:
// between paragraphs if it can, else between lines, else between words. A code
// block that is cut is closed, and opened again in the next part, and a quoted
// line that is cut goes on quoted. What is left
// after the last part is dropped, and the part says so.
func split(text string, limit, most int) []string {
	const cut = "\n\n… (cut: too long for Discord)"
	text = strings.ToValidUTF8(text, "?")
	var out []string
	open := ""  // the block that goes on
	again := "" // what a line that is cut starts with in the next part
	for {
		if open != "" {
			text = open + "\n" + text
		}
		text = again + text
		if units(text) <= limit {
			return append(out, text)
		}
		last := len(out) == most-1
		room := limit - len("\n"+fence)
		if last {
			room -= units(cut)
		}
		part, rest := cutAt(start(text, room), text, len(open)+len(again))
		// The rest of a quoted line is quoted too, or it would look like
		// SpaceMate's own words.
		again = ""
		if rest != "" && text[len(text)-len(rest)-1] != '\n' && strings.HasPrefix(part[strings.LastIndexByte(part, '\n')+1:], "> ") {
			again = "> "
		}
		if open = opened(part); open != "" {
			part += "\n" + fence
			// The block may end right here.
			if first, more, _ := strings.Cut(rest, "\n"); strings.TrimSpace(first) == fence {
				open, rest = "", strings.TrimLeft(more, "\n")
			}
		}
		if last {
			return append(out, part+cut)
		}
		out = append(out, part)
		if text = rest; strings.TrimSpace(text) == "" {
			return out
		}
	}
}

// cutAt finds the best place to cut text, of which head is what fits. The first
// skip bytes are repeated from the part before and do not count.
func cutAt(head, text string, skip int) (part, rest string) {
	enough := skip + 1 + (len(head)-skip)/3 // no part is much shorter than it could be
	for at := len(head); ; {
		if at = strings.LastIndex(head[:at], "\n\n"); at < enough {
			break
		}
		if opened(head[:at]) == "" {
			return head[:at], strings.TrimLeft(text[at:], "\n")
		}
	}
	if at := strings.LastIndexByte(head, '\n'); at >= enough {
		// A block that would only just begin goes to the next part as a whole.
		if prev := strings.LastIndexByte(head[:at], '\n'); prev >= enough && opened(head[:prev]) == "" && opened(head[:at]) != "" {
			at = prev
		}
		return head[:at], text[at+1:]
	}
	if at := strings.LastIndexByte(head, ' '); at >= enough {
		return head[:at], text[at+1:]
	}
	if head == "" { // cannot happen with a sensible limit
		_, n := utf8.DecodeRuneInString(text)
		return text[:n], text[n:]
	}
	return head, text[len(head):]
}
