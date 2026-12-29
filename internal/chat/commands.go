package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-spacemate/internal/board"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

const help = `I answer questions about this project and turn requests into task proposals. A person reviews every proposal in SpaceMate before anything happens.

Just write what you need, or use a command:
- **task** *what you need*: propose a task without the assistant, with the files of your message
- **tasks** *words*: the latest tasks, or those with these words
- **status** *ORB-42*: how far a task is
- **mine**: what you requested
- **space** *name*: which space this is about; in a direct message, choose one
- **spaces**: the spaces you take part in
- **new**: forget this conversation and start again
- **cancel**: stop what I am working on
- **link** *code*: in a direct message, link this account to your SpaceMate account`

// Commands are the words an adapter may put in Incoming.Command.
//
//nolint:gochecknoglobals // read-only
var Commands = []string{"help", "start", "ask", "task", "tasks", "status", "mine", "space", "spaces", "new", "cancel", "link"}

// FromMessage is the command of a shortcut on a message: propose what it
// says. Args is its text, for when there is no assistant.
const FromMessage = "from_message"

// Parse reads what follows a slash command. What does not start with a known
// word is a question.
func Parse(text string) (command, args string) {
	word, rest, _ := strings.Cut(strings.TrimSpace(text), " ")
	word = strings.ToLower(word)
	for _, c := range Commands {
		if word == c {
			if c == "ask" {
				return "", strings.TrimSpace(rest)
			}
			return c, strings.TrimSpace(rest)
		}
	}
	if word == "" {
		return "help", ""
	}
	return "", strings.TrimSpace(text)
}

// Plain finds commands in an ordinary message, where only what can mean
// nothing else is one.
func Plain(text string) (command, args string) {
	text = strings.TrimSpace(text)
	c, rest := Parse(text)
	switch {
	case c == "help" && rest == "", c == "status" && keyRE.FindString(strings.ToUpper(rest)) == strings.ToUpper(rest) && rest != "",
		c == "link" && len(rest) == 16, (c == "spaces" || c == "mine" || c == "cancel") && rest == "", c == "space" && rest != "" && !strings.Contains(rest, " "):
		return c, rest
	}
	return "", text
}

// command runs an explicit command, without the assistant. ok is false when
// the message is for the assistant after all.
func (s *Service) command(ctx context.Context, inv invocation, p place, who spaces.Identity) (r reply, ok bool) {
	in := inv.in
	switch in.Command {
	case "help", "start":
		return said("%s", help), true
	case "link":
		return s.link(ctx, in, who), true
	case "spaces":
		return s.listSpaces(ctx, in, p, who), true
	case "space":
		return s.chooseSpace(ctx, in, p, who), true
	case "cancel":
		if !in.Private { // nobody stops others
			return said("I can only stop requests of a direct message."), true
		}
		return said("Stopped."), true
	case "new":
		err := s.st.Tx(ctx, "chat.new", func(tx *sqlitedb.Tx) error {
			return saveMessage(ctx, tx, inv.conversation, "notice", Message{ID: "new:" + inv.id, AuthorName: "SpaceMate", Kind: Assistant, Text: "A new conversation begins here.", At: tx.Now()})
		})
		if err != nil {
			return reply{text: "That did not work. Please try again.", state: "failed", err: err}, true
		}
		if in.Args == "" {
			return said("We start again. What do you need?"), true
		}
		return r, false
	}
	if !p.ok {
		return said("%s", p.why), true
	}
	var text string
	var err error
	switch in.Command {
	case "task":
		return s.quickTask(ctx, inv, p), true
	case "tasks":
		text, err = s.tasksText(ctx, p, board.Query{Search: in.Args}, "No tasks found.")
	case "mine":
		text, err = s.tasksText(ctx, p, board.Query{Mine: true}, "You have not requested anything in this space.")
	case "status":
		var t board.Task
		if t, err = s.board.Get(ctx, p.scope, in.Args); err == nil {
			text = s.statusText(t, s.zone(ctx))
		}
	default:
		return said("I do not know this command.\n\n%s", help), true
	}
	if err != nil {
		return s.trouble(err), true
	}
	return said("%s", text), true
}

// trouble says why something was refused, or only that it failed.
func (s *Service) trouble(err error) reply {
	if c := apperr.CodeOf(err); c != apperr.CodeInternal && c != "" {
		return said("That did not work: %s.", strings.TrimSuffix(err.Error(), "."))
	}
	return reply{text: "That did not work. Please try again.", state: "failed", err: err}
}

func (s *Service) link(ctx context.Context, in Incoming, who spaces.Identity) reply {
	if !in.Private {
		return said("Send me the code in a direct message: here everybody can read it. Make a new code first.")
	}
	err := s.st.Tx(ctx, "chat.link", func(tx *sqlitedb.Tx) error { return s.spaces.Link(ctx, tx, who, in.Args) })
	if apperr.CodeOf(err) == apperr.CodeInvalid {
		return said("The code is wrong or too old. Make a new one in SpaceMate under Settings, Chat accounts.")
	}
	if err != nil {
		return reply{text: "That did not work. Please try again.", state: "failed", err: err}
	}
	return said("This account is now linked to your SpaceMate account. Write `spaces` to see your spaces.")
}

func (s *Service) listSpaces(ctx context.Context, in Incoming, p place, who spaces.Identity) reply {
	if !in.Private {
		if !p.ok {
			return said("%s", p.why)
		}
		return said("This channel is about %s.", p.space.Name)
	}
	list, err := s.spaces.For(ctx, who.Actor())
	if err != nil {
		return reply{text: "That did not work. Please try again.", state: "failed", err: err}
	}
	if len(list) == 0 {
		return said("You take part in no space. If you have a SpaceMate account, link it with `link` and a code from Settings, Chat accounts.")
	}
	var b strings.Builder
	b.WriteString("Your spaces:\n")
	for _, sp := range list {
		mark := ""
		if p.ok && sp.ID == p.space.ID {
			mark = " (current)"
		}
		fmt.Fprintf(&b, "- **%s** (`space %s`)%s\n", sp.Name, sp.Slug, mark)
	}
	r := said("%s", b.String())
	for _, sp := range list[:min(len(list), 20)] {
		r.choices = append(r.choices, Choice{Label: sp.Name, Command: "space", Args: sp.Slug})
	}
	return r
}

func (s *Service) chooseSpace(ctx context.Context, in Incoming, p place, who spaces.Identity) reply {
	if !in.Private {
		if !p.ok {
			return said("%s", p.why)
		}
		return said("This channel is about %s. Only an administrator can change that, in SpaceMate.", p.space.Name)
	}
	if in.Args == "" {
		return s.listSpaces(ctx, in, p, who)
	}
	list, err := s.spaces.For(ctx, who.Actor())
	if err != nil {
		return reply{text: "That did not work. Please try again.", state: "failed", err: err}
	}
	for _, sp := range list {
		if strings.EqualFold(sp.Slug, in.Args) || strings.EqualFold(sp.Name, in.Args) || sp.ID == in.Args {
			if err := s.st.Tx(ctx, "chat.space", func(tx *sqlitedb.Tx) error { return s.spaces.SetActiveSpace(ctx, tx, who.ID, sp.ID) }); err != nil {
				return reply{text: "That did not work. Please try again.", state: "failed", err: err}
			}
			return said("This conversation is now about %s.", sp.Name)
		}
	}
	return said("You take part in no space called %q. `spaces` lists yours.", in.Args)
}

func (s *Service) quickTask(ctx context.Context, inv invocation, p place) reply {
	title, rest, _ := strings.Cut(strings.TrimSpace(inv.in.Args), "\n")
	attached := s.ofRequest(ctx, inv)
	if title == "" && inv.in.Command == FromMessage && len(attached) > 0 {
		title = "Look at " + attached[0].Name
	}
	if title == "" {
		return said("Say what you need after the command, such as `task Make the font size adjustable`. The first line becomes the title.")
	}
	if p.access.Propose { // or it is refused below
		s.take(ctx, inv.in.Platform, attached, nil)
		attached = s.ofRequest(ctx, inv)
	}
	if r := []rune(title); len(r) > 200 {
		title, rest = string(r[:197])+"…", title+"\n"+rest
	}
	with, err := s.proposed(ctx, attached)
	if err != nil {
		return s.trouble(err)
	}
	t, _, err := s.propose(ctx, inv, p.scope.ForAssistant(), board.Input{Title: title, Description: rest, Type: "other", Priority: "normal"}, with)
	if err != nil {
		return s.trouble(err)
	}
	// The files are a paragraph of their own: a backquote in a title would
	// otherwise take their names out of code.
	r := said("Proposed [%s](%s): %s. It waits for review.\n\n%s", t.Key, s.board.Link(t), t.Title, s.filesLine(ctx, t.ID))
	r.left = s.notTaken(ctx, inv.in.Platform, attached)
	return r
}

func (s *Service) tasksText(ctx context.Context, p place, q board.Query, nothing string) (string, error) {
	page, err := s.board.List(ctx, []spaces.Scope{p.scope}, q, humakit.PageParams{Limit: 10})
	if err != nil || len(page.Items) == 0 {
		return nothing, err
	}
	var b strings.Builder
	for _, t := range page.Items {
		fmt.Fprintf(&b, "- [%s](%s) %s (%s)\n", t.Key, s.board.Link(t), t.Title, stateWords(t))
	}
	return b.String(), nil
}

func stateWords(t board.Task) string {
	switch t.State {
	case board.NeedsInformation:
		return "needs information"
	case board.Ready:
		return "ready for review"
	case board.Accepted:
		return "approved, on its way to SpaceMan"
	case board.InSpaceMan:
		if t.UpstreamState != "unknown" {
			return "in SpaceMan: " + strings.ReplaceAll(t.UpstreamState, "_", " ")
		}
		return "in SpaceMan"
	}
	return t.State
}

// zone is the time zone people are told times and dates in: the one of
// Settings, General, and UTC when none is set.
func (s *Service) zone(ctx context.Context) *time.Location {
	g, err := settings.General.Get(ctx, s.st.Read())
	if err == nil {
		var loc *time.Location
		if loc, err = time.LoadLocation(g.Timezone); err == nil { // "" is UTC
			return loc
		}
	}
	s.log.Warn("the time zone of the general settings could not be read, using UTC", "error", err)
	return time.UTC
}

func (s *Service) statusText(t board.Task, zone *time.Location) string {
	return fmt.Sprintf("[%s](%s) %s\nState: %s. Last change: %s.", t.Key, s.board.Link(t), t.Title, stateWords(t), t.UpdatedAt.In(zone).Format("2 January 2006, 15:04 MST"))
}

// fallback answers without the assistant: the tasks the message names, and
// what still works.
func (s *Service) fallback(ctx context.Context, p place, in Incoming, why string) reply {
	var b strings.Builder
	b.WriteString(why)
	for _, k := range keyRE.FindAllString(in.Message.Text, 3) {
		if t, err := s.board.Get(ctx, p.scope, k); err == nil {
			b.WriteString("\n\n" + s.statusText(t, s.zone(ctx)))
		}
	}
	b.WriteString("\n\nThe task board works as always")
	switch in.Platform {
	case Web:
		b.WriteString(": propose a task with New task.")
	case Slack, Discord:
		b.WriteString(": try `/spacemate task`, `/spacemate status` or `/spacemate help`.")
	default:
		b.WriteString(": try /task, /status or /help.")
	}
	return reply{text: b.String(), state: "done"}
}
