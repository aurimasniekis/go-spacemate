package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

const (
	// fetchFor is how long an answer waits for its files, all together.
	fetchFor = 30 * time.Second
	// threadFiles and threadBytes bound what is fetched of the discussion before
	// a request, the newest first.
	threadFiles = 10
	threadBytes = 50 << 20
	// maxImages is how many pictures the assistant sees, because each costs.
	maxImages = 5
	// albumWait is how long an album waits for its next picture. Telegram sends
	// each as a message of its own.
	albumWait = 2 * time.Second
	// lateFiles is a request without an answer: it only fetches what came for a
	// message that is being answered already.
	lateFiles = "late_files"
)

// payer is whose limit a file counts for: the account, or the chat identity of
// somebody without one.
func payer(a spaces.Actor) string {
	if a.UserID != "" {
		return a.UserID
	}
	return a.IdentityID
}

// announce stores which files a stored message has, without fetching them.
func announce(ctx context.Context, tx *sqlitedb.Tx, conversation, platform, pays string, m Message) error {
	if len(m.Attached) == 0 {
		return nil
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT seq FROM conversation_messages WHERE conversation_id = ? AND external_id = ?`, conversation, m.ID).Scan(&seq); err != nil {
		return err
	}
	return files.Announce(ctx, tx, seq, pays, platform, m.Attached)
}

// supply stores a message that came along with a request, if it has files to
// hang on it. One that is there already stays as it is.
func supply(ctx context.Context, tx *sqlitedb.Tx, conversation, platform, pays string, m Message) error {
	if len(m.Attached) == 0 {
		return nil
	}
	var known bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM conversation_messages WHERE conversation_id = ? AND external_id = ?)`, conversation, m.ID).Scan(&known); err != nil {
		return err
	}
	if !known {
		if err := saveMessage(ctx, tx, conversation, "context", m); err != nil {
			return err
		}
	}
	return announce(ctx, tx, conversation, platform, pays, m)
}

// hasLines reports whether text is in earlier as whole lines: a caption is not
// dropped because its words are part of another one.
func hasLines(earlier, text string) bool {
	return strings.Contains("\n"+earlier+"\n", "\n"+text+"\n")
}

// join adds another message of an album to the request its first one made.
func (s *Service) join(ctx context.Context, tx *sqlitedb.Tx, in Incoming) error {
	var id, conv, state, request string
	if err := tx.QueryRowContext(ctx, `SELECT id, conversation_id, state, request FROM invocations WHERE dedupe_key = ?`, in.Key).Scan(&id, &conv, &state, &request); err != nil {
		return err
	}
	var first Incoming
	if err := json.Unmarshal([]byte(request), &first); err != nil {
		return err
	}
	who, err := s.spaces.Meet(ctx, tx, in.Person)
	if err != nil {
		return err
	}
	count := func() (n int, err error) {
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM message_files mf JOIN conversation_messages m ON m.seq = mf.message WHERE m.conversation_id = ? AND m.external_id = ?`, conv, first.Message.ID).Scan(&n)
		return n, err
	}
	had, err := count()
	if err != nil {
		return err
	}
	piece, text, late := in.Message.ID, in.Message.Text, in
	// A caption that was already answered on its own is not said a second time,
	// also when the request of the album is queued again after a crash.
	var captioned bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM invocations WHERE dedupe_key = ?)`, first.Key+":caption:"+piece).Scan(&captioned); err != nil {
		return err
	}
	if captioned {
		text = OnlyFiles
	}
	in.Message.ID = first.Message.ID
	if err := announce(ctx, tx, conv, in.Platform, payer(who.Actor()), in.Message); err != nil {
		return err
	}
	has, err := count()
	if err != nil {
		return err
	}
	switch {
	case state == "queued":
		// A caption may be with any of them, and more than one may have one.
		if text != OnlyFiles && !hasLines(first.Message.Text, text) {
			if first.Message.Text == OnlyFiles {
				first.Message.Text, first.Args = text, in.Args
				if first.Command != limited { // a caption does not lift the limit
					first.Command = in.Command
				}
			} else {
				first.Message.Text, first.Args = first.Message.Text+"\n"+text, strings.TrimPrefix(first.Args+"\n"+text, "\n")
			}
			b, err := json.Marshal(first)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE invocations SET request = ? WHERE id = ?`, string(b), id); err != nil {
				return err
			}
			if err := saveMessage(ctx, tx, conv, "trigger", first.Message); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE invocations SET next_attempt_at = ? WHERE id = ?`, tx.Now().Add(albumWait).UnixMilli(), id); err != nil {
			return err
		}
	case has > had:
		only := first
		only.Command, only.Key = lateFiles, first.Key+":late:"+piece
		b, err := json.Marshal(only)
		if err != nil {
			return err
		}
		if id, err = ulid.NewPrefixed("inv"); err != nil {
			return err
		}
		// Nobody asked for it, so it does not count for anybody's hour.
		if _, err := tx.ExecContext(ctx, `INSERT INTO invocations (id, seq, dedupe_key, conversation_id, requester, space_id, request, state, next_attempt_at, created_at)
			VALUES (?, (SELECT coalesce(max(seq), 0) + 1 FROM invocations), ?, ?, '', '', ?, 'queued', ?, ?)`, id, only.Key, conv, string(b), tx.NowMillis(), tx.NowMillis()); err != nil {
			return err
		}
	}
	// The answer has started without this caption: it is a request of its own,
	// a reply to the album, whose files are then its files too.
	if state != "queued" && piece != first.Message.ID && text != OnlyFiles && !hasLines(first.Message.Text, text) {
		late.Key, late.Album = first.Key+":caption:"+piece, false
		late.Message.ReplyTo, late.Message.Attached = first.Message.ID, nil
		next, err := ulid.NewPrefixed("inv")
		if err != nil {
			return err
		}
		if _, err := s.add(ctx, tx, next, &late); err != nil {
			return err
		}
	}
	tx.AfterCommit(func() { kick(s.wake) })
	return nil
}

// asked are the messages a request is about: itself, and what it replies to or
// what was selected.
func asked(in Incoming) []string {
	ids := []string{in.Message.ID}
	add := func(id string) {
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	add(in.Message.ReplyTo)
	add(in.Until)
	for _, m := range in.Supplied {
		add(m.ID)
	}
	return ids
}

// ofRequest returns the files of the messages a request is about.
func (s *Service) ofRequest(ctx context.Context, inv invocation) []files.File {
	all, err := files.OfConversation(ctx, s.st.Read(), inv.conversation)
	if err != nil {
		s.log.Error("read the files of a request", "invocation", inv.id, "error", err)
	}
	out := []files.File{}
	for _, id := range asked(inv.in) {
		out = append(out, all[id]...)
	}
	return out
}

// take fetches the files that wait: all of own, and of the others, the newest
// first, as many as the limits allow. The caller has checked that the person has
// access here. It waits for fetchFor at most.
func (s *Service) take(ctx context.Context, platform string, own, others []files.File) {
	list := slices.DeleteFunc(slices.Clone(own), func(f files.File) bool { return f.State != files.Waiting })
	n, size := 0, int64(0)
	for _, f := range others {
		if f.State != files.Waiting && f.State != files.Stored {
			continue
		}
		n, size = n+1, size+f.Size
		if f.State == files.Stored {
			continue
		}
		if n <= threadFiles && size <= threadBytes {
			list = append(list, f)
		} else if err := s.files.Leave(ctx, f.ID, files.Refuse, files.ReasonThread); err != nil {
			s.log.Error("leave a file", "file", f.ID, "error", err)
		}
	}
	if len(list) == 0 {
		return
	}
	from, ok := s.platforms[platform].(Fetcher)
	if !ok {
		return
	}
	within := fetchFor
	if end, ok := ctx.Deadline(); ok {
		within = min(within, time.Until(end)/2) // the rest is for the answer
	}
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	var wg sync.WaitGroup
	for _, f := range list {
		wg.Go(func() {
			if err := s.files.Take(ctx, f.ID, from.Fetch); err != nil {
				s.log.Warn("a file was not taken", "platform", platform, "file", f.ID, "error", clean(err.Error(), 300))
			}
		})
	}
	wg.Wait()
}

// withFiles gives the messages of a discussion their files, after fetching what
// is missing. left names what this request could not take, for the person.
func (s *Service) withFiles(ctx context.Context, inv invocation, h *History, began time.Time) (left string) {
	own := asked(inv.in)
	set := func() (mine, others []files.File) {
		all, err := files.OfConversation(ctx, s.st.Read(), inv.conversation)
		if err != nil {
			s.log.Error("read the files of a discussion", "invocation", inv.id, "error", err)
		}
		for i := range h.Messages {
			h.Messages[i].Files = all[h.Messages[i].ID]
		}
		for _, id := range own {
			mine = append(mine, all[id]...)
		}
		for _, m := range slices.Backward(h.Messages) {
			if !slices.Contains(own, m.ID) {
				others = append(others, m.Files...)
			}
		}
		return mine, others
	}
	mine, others := set()
	if inv.in.Platform == Web {
		return "" // they are here, or there would be no message
	}
	waited := map[string]bool{}
	for _, f := range others {
		waited[f.ID] = f.State == files.Waiting || !f.CreatedAt.Before(began.Truncate(time.Millisecond))
	}
	s.take(ctx, inv.in.Platform, mine, others)
	mine, others = set()
	// What an earlier answer named already is not named again.
	return s.notTaken(ctx, inv.in.Platform, append(mine, slices.DeleteFunc(others, func(f files.File) bool { return !waited[f.ID] })...))
}

// notTaken says which files are not there, and why.
func (s *Service) notTaken(ctx context.Context, platform string, list []files.File) string {
	const most = 5
	cfg, err := settings.Files.Get(ctx, s.st.Read())
	if err != nil {
		return ""
	}
	out := []string{}
	for _, f := range list {
		if f.State == files.Refuse || f.State == files.Failed {
			out = append(out, inert(f.Name)+" ("+why(f.Reason, platform, cfg)+")")
		}
	}
	if len(out) == 0 {
		return ""
	}
	if n := len(out) - most; n > 0 {
		out = append(out[:most], fmt.Sprintf("and %d more", n))
	}
	return "Not taken along: " + strings.Join(out, ", ") + "."
}

// inert writes a file name as code, so that it cannot be a link, a mention or
// formatting.
func inert(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "'") + "`"
}

// filesLine says which files a task has, from what is stored: what the model or
// the person said about them may be wrong.
func (s *Service) filesLine(ctx context.Context, task string) string {
	const most = 3
	list, err := files.OfTask(ctx, s.st.Read(), task)
	if err != nil {
		s.log.Error("read the files of a task", "task", task, "error", err)
		return ""
	}
	if len(list) == 0 {
		return "No files."
	}
	if len(list) > most {
		return fmt.Sprintf("Files: %d.", len(list))
	}
	names := []string{}
	for _, f := range list {
		names = append(names, inert(f.Name))
	}
	return "Files: " + strings.Join(names, ", ") + "."
}

// why is a reason in words, for people on a platform.
func why(reason, platform string, cfg settings.FilesValues) string {
	switch reason {
	case files.ReasonTooLarge:
		return fmt.Sprintf("larger than %d MB", cfg.FileMB)
	case files.ReasonFull:
		return "there is no room for more files; an administrator can make some"
	case files.ReasonPerson:
		return fmt.Sprintf("more than %d MB from you in 24 hours; try again later", cfg.PersonDailyMB)
	case files.ReasonTooMany:
		return fmt.Sprintf("more than %d files in a message", cfg.MessageFiles)
	case files.ReasonThread:
		return fmt.Sprintf("only the newest %d files of a discussion are read, up to %d MB", threadFiles, threadBytes>>20)
	case files.ReasonPlatform:
		return "Telegram gives bots files of at most 20 MB"
	case files.ReasonExternal:
		return "it is not stored in " + names[platform] + "; send the file itself"
	case files.ReasonPermission:
		if platform == Slack {
			return "SpaceMate may not open files in Slack; an administrator can add the permission files:read"
		}
		return "SpaceMate may not open files in " + names[platform]
	case files.ReasonGone:
		return "it is not there any more"
	case files.ReasonSlow:
		return "fetching it took too long; send it again"
	}
	return "it could not be fetched; send it again"
}

// shownFile is a file as the model reads about it.
type shownFile struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Type  string `json:"type,omitempty"`
	Size  int64  `json:"size"`
	Image int    `json:"image,omitempty"`
	Not   string `json:"not_available,omitempty"`
}

// about describes files. shown has the numbers of the pictures the model sees.
func about(list []files.File, shown map[string]int) []shownFile {
	out := []shownFile{}
	for _, f := range list {
		x := shownFile{ID: f.ID, Name: f.Name, Type: f.MediaType, Size: f.Size, Image: shown[f.ID]}
		if f.State != files.Stored {
			x.ID, x.Not = "", f.State
			if f.Reason != "" {
				x.Not += ": " + f.Reason
			}
		}
		out = append(out, x)
	}
	return out
}

// pictures loads what the assistant sees: the pictures of the request, then of
// the message it replies to or that was selected, then the newest of the
// discussion. shown says which number each has.
func (s *Service) pictures(ctx context.Context, in Incoming, h History) (list []Image, shown map[string]int) {
	shown = map[string]int{}
	add := func(m Message) {
		for _, f := range m.Files {
			if f.Kind != files.Image || f.State != files.Stored || shown[f.ID] > 0 || len(list) >= maxImages {
				continue
			}
			mediaType, data, err := s.content(ctx, f.ID, true, -1)
			if err != nil {
				s.log.Warn("load a picture for the assistant", "file", f.ID, "error", err)
				continue
			}
			label, _ := json.Marshal(map[string]string{"name": f.Name, "author": m.AuthorName})
			list = append(list, Image{Label: fmt.Sprintf("Image %d: %s", len(list)+1, label), MediaType: mediaType, Data: data})
			shown[f.ID] = len(list)
		}
	}
	for _, id := range asked(in) {
		if i := slices.IndexFunc(h.Messages, func(m Message) bool { return m.ID == id }); i >= 0 {
			add(h.Messages[i])
		}
	}
	for _, m := range slices.Backward(h.Messages) {
		add(m)
	}
	return list, shown
}

// content reads a file, or its reduced copy, up to most bytes; -1: all.
func (s *Service) content(ctx context.Context, id string, preview bool, most int64) (mediaType string, b []byte, err error) {
	f, mediaType, err := s.files.Open(ctx, id, preview)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = f.Close() }()
	var r io.Reader = f
	if most >= 0 {
		r = io.LimitReader(f, most)
	}
	b, err = io.ReadAll(r)
	return mediaType, b, err
}

// proposed is which files a proposal gets when nobody says: those of the request
// that are there, as many as a task may have.
func (s *Service) proposed(ctx context.Context, list []files.File) ([]string, error) {
	cfg, err := settings.Files.Get(ctx, s.st.Read())
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, f := range list {
		if f.State == files.Stored && !slices.Contains(ids, f.ID) && len(ids) < cfg.TaskFiles {
			ids = append(ids, f.ID)
		}
	}
	return ids, nil
}
