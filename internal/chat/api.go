package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/sse"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-spacemate/internal/files"
	"github.com/aurimasniekis/go-spacemate/internal/httpapi"
	"github.com/aurimasniekis/go-spacemate/internal/identity"
	"github.com/aurimasniekis/go-spacemate/internal/modules"
	"github.com/aurimasniekis/go-spacemate/internal/publish"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
	"github.com/aurimasniekis/go-spacemate/internal/spaces"
	"github.com/aurimasniekis/go-spacemate/internal/storage"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

// Conversation is a thread or chat.
type Conversation struct {
	ID        string    `json:"id"`
	Platform  string    `json:"platform" enum:"web,slack,telegram,discord"`
	SpaceID   string    `json:"space_id"`
	SpaceSlug string    `json:"space_slug"`
	SpaceName string    `json:"space_name"`
	Title     string    `json:"title"`
	Channel   string    `json:"channel" doc:"Name of the channel; empty for a private conversation"`
	URL       string    `json:"url"`
	Private   bool      `json:"private"`
	Mine      bool      `json:"mine" doc:"The caller can continue it here"`
	Working   bool      `json:"working" doc:"An answer is being made"`
	UpdatedAt time.Time `json:"updated_at"`

	user, linked string
}

// Shown is a message with its part in the conversation.
type Shown struct {
	Message
	Role  string       `json:"role" enum:"trigger,context,answer,notice" doc:"trigger: addressed to SpaceMate; context: only read along"`
	Files []files.File `json:"files"`
	From  string       `json:"from,omitempty" enum:"project_space" doc:"project_space: the message has what a project's space answered in SpaceMan"`
}

// Request is what became of a message to SpaceMate.
type Request struct {
	ID          string    `json:"id"`
	MessageID   string    `json:"message_id"`
	State       string    `json:"state" enum:"queued,running,done,failed,canceled"`
	Error       string    `json:"error" doc:"For administrators"`
	HistoryNote string    `json:"history_note" doc:"Why part of the discussion was missing"`
	Tools       []string  `json:"tools" doc:"What the assistant looked at"`
	DurationMS  int64     `json:"duration_ms"`
	CostUSD     float64   `json:"cost_usd"`
	Model       string    `json:"model"`
	CreatedAt   time.Time `json:"created_at"`
}

// Thread is a conversation with its messages.
type Thread struct {
	Conversation
	Messages []Shown   `json:"messages"`
	Requests []Request `json:"requests"`
	Tasks    []string  `json:"tasks" doc:"Keys of the tasks proposed in it"`

	Question *SpaceQuestion `json:"question,omitempty" doc:"The question to the project's space that is still open"`
}

const conversationColumns = `c.id, c.platform, coalesce(c.space_id, ''), coalesce(s.slug, ''), coalesce(s.name, ''), c.title,
	coalesce((SELECT b.name FROM chat_bindings b WHERE b.platform = c.platform AND b.installation = c.installation AND b.channel_id = c.channel_id ORDER BY b.topic_id LIMIT 1), ''),
	c.url, c.private, EXISTS (SELECT 1 FROM invocations i WHERE i.conversation_id = c.id AND i.state IN ('queued', 'running')), c.updated_at, coalesce(c.user_id, ''),
	coalesce((SELECT e.user_id FROM external_identities e WHERE e.id = c.identity_id), '')
	FROM conversations c LEFT JOIN spaces s ON s.id = c.space_id`

func scanConversation(row func(...any) error) (c Conversation, err error) {
	var at int64
	err = row(&c.ID, &c.Platform, &c.SpaceID, &c.SpaceSlug, &c.SpaceName, &c.Title, &c.Channel, &c.URL, &c.Private, &c.Working, &at, &c.user, &c.linked)
	c.UpdatedAt = sqlitedb.FromMillis(at)
	if c.Private {
		c.Channel = ""
	}
	return c, err
}

// see decides who reads a conversation. A private one is only for its person.
// A shared thread is for those who wrote in it and for the space's reviewers:
// a channel may be closed to other members of the space.
func (s *Service) see(ctx context.Context, a spaces.Actor, c *Conversation) (bool, error) {
	if a.UserID == "" {
		return false, nil
	}
	if a.TokenID != "" {
		if ok, err := s.spaces.Reaches(ctx, a.TokenID, c.SpaceID); !ok || err != nil {
			return false, err
		}
	}
	if c.Private {
		c.Mine = c.Platform == Web && c.user == a.UserID
		return c.Mine || c.linked == a.UserID, nil
	}
	if c.SpaceID == "" {
		return false, nil
	}
	_, acc, err := s.spaces.Direct(a, c.SpaceID).Look(ctx, s.st.Read())
	if err != nil || acc.Review || acc.Manage || !acc.Read {
		return acc.Review || acc.Manage, err
	}
	var wrote int
	err = s.st.Read().QueryRowContext(ctx, `SELECT count(*) FROM conversation_messages m JOIN conversations c ON c.id = m.conversation_id
		JOIN external_identities e ON e.platform = c.platform AND e.installation = c.installation AND e.external_id = m.author_id WHERE c.id = ? AND e.user_id = ?`, c.ID, a.UserID).Scan(&wrote)
	return wrote > 0, err
}

//nolint:gochecknoglobals // sentinel
var errNoConversation = apperr.New(apperr.CodeNotFound, "no such conversation")

func (s *Service) load(ctx context.Context, id string) (Conversation, error) {
	c, err := scanConversation(s.st.Read().QueryRowContext(ctx, `SELECT `+conversationColumns+` WHERE c.id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		err = errNoConversation
	}
	return c, err
}

func (s *Service) opened(ctx context.Context, id string) (spaces.Actor, Conversation, error) {
	a, err := spaces.Caller(ctx)
	if err != nil {
		return a, Conversation{}, err
	}
	c, err := s.load(ctx, id)
	if err != nil {
		return a, c, err
	}
	ok, err := s.see(ctx, a, &c)
	if err == nil && !ok {
		err = errNoConversation
	}
	return a, c, err
}

func (s *Service) list(ctx context.Context, space string) ([]Conversation, error) {
	a, err := spaces.Caller(ctx)
	if err != nil {
		return nil, err
	}
	// The spaces of a narrowed token, before the limit: what it may see must
	// not be crowded out by what it may not.
	only := []string{}
	if a.TokenID != "" {
		p, err := s.spaces.ClientPolicyOf(ctx, a.TokenID)
		if err != nil {
			return nil, err
		}
		if p != nil {
			only = append(only, p.SpaceIDs...)
		}
	}
	spaceIDs, err := json.Marshal(only)
	if err != nil {
		return nil, err
	}
	reviewed, readable, err := s.reach(ctx, a)
	if err != nil {
		return nil, err
	}
	// The query leaves out most of what the person may not see, and see decides.
	// So it goes on until there are enough, or no more.
	const enough = 100
	out := []Conversation{}
	at, before := int64(math.MaxInt64), ""
	for {
		page, err := s.candidates(ctx, a.UserID, space, reviewed, readable, string(spaceIDs), at, before, enough)
		if err != nil {
			return nil, err
		}
		for _, c := range page {
			ok, err := s.see(ctx, a, &c)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, c)
			}
			if len(out) == enough {
				return out, nil
			}
			at, before = c.UpdatedAt.UnixMilli(), c.ID
		}
		if len(page) < enough {
			return out, nil
		}
	}
}

// reach returns, as JSON lists of IDs, the spaces whose threads the actor all
// sees, and those where they see the ones they wrote in.
func (s *Service) reach(ctx context.Context, a spaces.Actor) (reviewed, readable string, err error) {
	all, err := s.spaces.All(ctx)
	if err != nil {
		return "", "", err
	}
	review, read := []string{}, []string{}
	for _, sp := range all {
		acc, err := s.spaces.Access(ctx, s.st.Read(), a, sp)
		if err != nil {
			return "", "", err
		}
		if (acc.Review || acc.Manage) && (acc.Read || acc.Manage) {
			review = append(review, sp.ID)
		}
		if acc.Read || acc.Review || acc.Manage {
			read = append(read, sp.ID)
		}
	}
	x, err1 := json.Marshal(review)
	y, err2 := json.Marshal(read)
	return string(x), string(y), errors.Join(err1, err2)
}

// candidates is a page of the conversations the person may see, newest first;
// see decides about each.
func (s *Service) candidates(ctx context.Context, user, space, reviewed, readable, only string, at int64, before string, limit int) ([]Conversation, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT `+conversationColumns+` WHERE (?1 = '' OR c.space_id = ?1 OR s.slug = ?1) AND (c.updated_at, c.id) < (?3, ?4)
		AND (json_array_length(?7) = 0 OR c.space_id IN (SELECT value FROM json_each(?7))) AND CASE WHEN c.private = 1
		THEN c.user_id = ?2 OR c.identity_id IN (SELECT id FROM external_identities WHERE user_id = ?2)
		ELSE c.space_id IN (SELECT value FROM json_each(?5)) OR c.space_id IN (SELECT value FROM json_each(?8))
			AND EXISTS (SELECT 1 FROM external_identities e JOIN conversation_messages m ON m.conversation_id = c.id AND m.author_id = e.external_id
				WHERE e.user_id = ?2 AND e.platform = c.platform AND e.installation = c.installation) END ORDER BY c.updated_at DESC, c.id DESC LIMIT ?6`,
		space, user, at, before, reviewed, limit, only, readable)
	return store.Collect(rows, err, func(r *sql.Rows) (Conversation, error) { return scanConversation(r.Scan) })
}

func (s *Service) thread(ctx context.Context, c Conversation, admin bool) (t Thread, err error) {
	t.Conversation = c
	// One snapshot: a request must not look finished without its answer.
	q, err := s.st.Read().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return t, err
	}
	defer func() { _ = q.Rollback() }()
	rows, err := q.QueryContext(ctx, `SELECT external_id, author_id, author_name, author_kind, kind, content, reply_to, sent_at FROM (SELECT * FROM conversation_messages WHERE conversation_id = ?
		ORDER BY sent_at DESC, seq DESC LIMIT 500) ORDER BY sent_at, seq`, c.ID)
	if t.Messages, err = store.Collect(rows, err, func(r *sql.Rows) (m Shown, err error) {
		var at int64
		err = r.Scan(&m.ID, &m.AuthorID, &m.AuthorName, &m.Kind, &m.Role, &m.Text, &m.ReplyTo, &at)
		m.At = sqlitedb.FromMillis(at)
		return m, err
	}); err != nil {
		return t, err
	}
	attached, err := files.OfConversation(ctx, q, c.ID)
	if err != nil {
		return t, err
	}
	answers, err := answersOfSpaces(ctx, q, c.ID)
	if err != nil {
		return t, err
	}
	if t.Question, err = openQuestion(ctx, q, c.ID); err != nil {
		return t, err
	}
	for i, m := range t.Messages {
		if answers[m.ID] {
			t.Messages[i].From = ProjectSpace
		}
		if t.Messages[i].Files = attached[m.ID]; t.Messages[i].Files == nil {
			t.Messages[i].Files = []files.File{}
		}
	}
	rows, err = q.QueryContext(ctx, `SELECT id, coalesce(json_extract(request, '$.message.id'), ''), state, error, history_note, coalesce((SELECT group_concat(DISTINCT tool) FROM assistant_tool_calls WHERE invocation_id = i.id), ''),
		duration_ms, cost_usd, model, created_at FROM (SELECT * FROM invocations WHERE conversation_id = ? AND coalesce(json_extract(request, '$.command'), '') <> ? ORDER BY seq DESC LIMIT 200) i ORDER BY seq`, c.ID, lateFiles)
	if t.Requests, err = store.Collect(rows, err, func(r *sql.Rows) (x Request, err error) {
		var at int64
		var tools string
		err = r.Scan(&x.ID, &x.MessageID, &x.State, &x.Error, &x.HistoryNote, &tools, &x.DurationMS, &x.CostUSD, &x.Model, &at)
		x.CreatedAt, x.Tools = sqlitedb.FromMillis(at), []string{}
		if tools != "" {
			x.Tools = strings.Split(tools, ",")
		}
		if !admin {
			x.Error, x.CostUSD = "", 0
		}
		return x, err
	}); err != nil {
		return t, err
	}
	rows, err = q.QueryContext(ctx, `SELECT task_key FROM tasks WHERE conversation_id = ? ORDER BY seq`, c.ID)
	t.Tasks, err = store.Collect(rows, err, func(r *sql.Rows) (k string, err error) { err = r.Scan(&k); return k, err })
	return t, err
}

// post sends a message of the web or the API. An empty conversation starts
// one.
func (s *Service) post(ctx context.Context, a spaces.Actor, space, conversation, text string, attach []string) (id string, err error) {
	if text = strings.TrimSpace(text); text == "" {
		return "", apperr.New(apperr.CodeInvalid, "write something first")
	}
	// Sent once, even when the answer was lost and it is sent again.
	if len(attach) > 0 {
		if id, err = files.SentAs(ctx, s.st.Read(), a.UserID, space, conversation, text, attach); err != nil || id != "" {
			return id, err
		}
	}
	if err := s.spaces.Spend(ctx, a); err != nil {
		return "", err
	}
	msg, err := ulid.NewPrefixed("msg")
	if err != nil {
		return "", err
	}
	thread := msg
	if conversation != "" {
		if err := s.st.Read().QueryRowContext(ctx, `SELECT thread_id FROM conversations WHERE id = ?`, conversation).Scan(&thread); err != nil {
			return "", err
		}
	}
	command, args := Plain(text)
	if !slices.Contains([]string{"help", "status", "mine"}, command) {
		command, args = "", ""
	}
	a = a.Stored()
	_, err = s.Accept(ctx, Incoming{Key: "web:" + msg, Platform: Web, ThreadID: thread, Private: true, SpaceID: space, Actor: a, Command: command, Args: args, Files: attach,
		Message: Message{ID: msg, AuthorID: a.UserID, AuthorName: a.Name, Kind: Human, Text: text, At: time.Now().UTC()}})
	if err != nil {
		return "", err
	}
	err = s.st.Read().QueryRowContext(ctx, `SELECT id FROM conversations WHERE platform = 'web' AND thread_id = ?`, thread).Scan(&id)
	return id, err
}

// AskAnswer answers a question of an API client.
type AskAnswer struct {
	Answer         string   `json:"answer"`
	ConversationID string   `json:"conversation_id"`
	State          string   `json:"state"`
	Tasks          []string `json:"tasks" doc:"Keys of proposals it made"`

	Question *AskedQuestion `json:"question,omitempty" doc:"Set when the project's space was asked; its answer comes later"`
}

// AskedQuestion names a question that was asked while answering.
type AskedQuestion struct {
	ID    string `json:"id"`
	State string `json:"state" enum:"approval,asking,waiting,canceling,ended"`
}

// ask posts a question and waits for the answer.
func (s *Service) ask(ctx context.Context, a spaces.Actor, space, question string) (out AskAnswer, err error) {
	id, err := s.post(ctx, a, space, "", question, nil)
	if err != nil {
		return out, err
	}
	sub := s.live.Subscribe(64, id)
	defer sub.Close()
	out.ConversationID = id
	var invocation string
	for {
		err := s.st.Read().QueryRowContext(ctx, `SELECT id, state, answer FROM invocations WHERE conversation_id = ? ORDER BY seq DESC LIMIT 1`, id).Scan(&invocation, &out.State, &out.Answer)
		if err != nil {
			return out, err
		}
		if out.State != "queued" && out.State != "running" {
			break
		}
		for done := false; !done; {
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			case l := <-sub.C():
				done = l.Done
			case <-time.After(2 * time.Second):
				done = true
			}
		}
	}
	if q, err := ofInvocation(ctx, s.st.Read(), invocation); err != nil {
		return out, err
	} else if q != nil {
		out.Question = &AskedQuestion{ID: q.id, State: q.state}
	}
	rows, err := s.st.Read().QueryContext(ctx, `SELECT task_key FROM tasks WHERE conversation_id = ? ORDER BY seq`, id)
	out.Tasks, err = store.Collect(rows, err, func(r *sql.Rows) (k string, err error) { err = r.Scan(&k); return k, err })
	return out, err
}

// download answers with a file of a conversation to whoever may open it.
func (s *Service) download(w http.ResponseWriter, r *http.Request) {
	a, c, err := s.opened(r.Context(), r.PathValue("id"))
	var f files.File
	if err == nil {
		f, err = s.files.InConversation(r.Context(), c.ID, r.PathValue("file"))
	}
	if err != nil {
		_ = apperr.WriteProblem(w, r, err)
		return
	}
	s.files.Serve(w, r, a.UserID, f, r.URL.Query().Get("preview") == "true")
}

func (s *Service) stream(w http.ResponseWriter, r *http.Request) {
	_, c, err := s.opened(r.Context(), r.PathValue("id"))
	if err != nil {
		_ = apperr.WriteProblem(w, r, err)
		return
	}
	sub := s.live.Subscribe(256, c.ID)
	defer sub.Close()
	out, err := sse.NewWriter(w)
	if err != nil {
		return
	}
	beat := time.NewTicker(20 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case l := <-sub.C():
			if out.Event("answer", "", l) != nil {
				return
			}
		case <-beat.C:
			// Who loses access stops reading, also in the middle.
			if _, _, err := s.opened(r.Context(), c.ID); err != nil || out.Comment("") != nil {
				return
			}
		}
	}
}

// AssistantStatus is how the assistant is doing.
type AssistantStatus struct {
	Enabled  bool    `json:"enabled"`
	Requests int     `json:"requests" doc:"In the last 24 hours"`
	Failed   int     `json:"failed"`
	Waiting  int     `json:"waiting"`
	CostUSD  float64 `json:"cost_usd"`
}

// TestAnswer is the result of a try.
type TestAnswer struct {
	OK      bool    `json:"ok"`
	Message string  `json:"message"`
	Model   string  `json:"model"`
	CostUSD float64 `json:"cost_usd"`
}

func (s *Service) try(ctx context.Context) (TestAnswer, error) {
	cfg, err := settings.Assistant.Get(ctx, s.st.Read())
	if err != nil {
		return TestAnswer{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	a, err := s.think(ctx, cfg, Job{System: "You are a connection test.", Prompt: "Answer with the word ready."})
	if err != nil {
		return TestAnswer{Message: clean(err.Error(), 500), Model: a.Model, CostUSD: a.CostUSD}, nil
	}
	return TestAnswer{OK: true, Message: clean(a.Text, 200), Model: a.Model, CostUSD: a.CostUSD}, nil
}

// Module returns the feature.
func (s *Service) Module() modules.Module {
	return modules.Module{
		ID: "conversations",
		Permissions: []identity.Permission{
			{Permission: identity.AssistantUse, Label: "Ask the assistant", From: identity.RoleViewer},
			{Permission: identity.ConversationsInspect, Label: "Read others' conversations to find a fault; each time is recorded", From: identity.RoleAdmin},
		},
		Operations: s.operations,
		Settings:   []settings.Raw{settings.Assistant},
		Kinds:      map[string]rbac.Permission{"conversation": identity.AssistantUse, "notification": identity.TasksRead},
		Visible: map[string]func(context.Context, string) bool{
			"conversation": func(ctx context.Context, id string) bool { _, _, err := s.opened(ctx, id); return err == nil },
			"notification": func(ctx context.Context, id string) bool {
				a, err := spaces.Caller(ctx)
				var n int
				return err == nil && s.st.Read().QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE id = ? AND user_id = ?`, id, a.UserID).Scan(&n) == nil && n > 0
			},
		},
		Events: []publish.EventType{
			{Name: "inquiry.answered", Description: "The assistant answered somebody. The event does not say what."},
			{Name: "inquiry.failed", Description: "The assistant could not answer."},
			{Name: "space_question.proposed", Description: "A question to a project's space waits for a member to allow it."},
			{Name: "space_question.allowed", Description: "A member allowed a question to a project's space."},
			{Name: "space_question.asked", Description: "A question is being sent to a project's space. The event does not say what."},
			{Name: "space_question.answered", Description: "A project's space answered a question."},
			{Name: "space_question.declined", Description: "A project's space declined to answer."},
			{Name: "space_question.failed", Description: "A project's space could not answer."},
			{Name: "space_question.expired", Description: "Nobody in the project's space got to the question in time."},
			{Name: "space_question.canceled", Description: "A question was canceled, here or in SpaceMan."},
			{Name: "space_question.not_asked", Description: "A question did not reach SpaceMan."},
			{Name: "space_question.unclear", Description: "It is not certain that SpaceMan got a question."},
			{Name: "space_question.lost", Description: "The answer to a question cannot be had any more."},
			{Name: "space_question.withheld", Description: "A question ended and whoever asked may not be told."},
			{Name: "space_question.not_approved", Description: "No member allowed a question in time."},
			{Name: "space_question.refused", Description: "A member allowed a question that could not be asked any more."},
		},
		Routes: []modules.Route{
			{Pattern: "GET /conversations/{id}/stream", Rule: httpapi.Can(identity.AssistantUse), Handler: http.HandlerFunc(s.stream)},
			{Pattern: "GET /conversations/{id}/files/{file}", Rule: httpapi.Can(identity.AssistantUse), Handler: http.HandlerFunc(s.download)},
		},
		Workers: []func(context.Context){s.Run, s.SendAll, s.ShareAll, s.AskProjects},
		Storage: []storage.Category{
			storage.Table{Name: "conversation_messages", Time: "stored_at", Bytes: "length(content) + length(author_name) + 100"}.
				Category(s.st, "conversations", "Conversation messages", "What was said to SpaceMate, read along and answered. Tasks keep what they need."),
			storage.Table{Name: "outgoing_messages", Time: "created_at", Bytes: "length(body) + length(destination) + 100", Keep: "state IN ('pending', 'sending')"}.
				Category(s.st, "chat_messages", "Sent chat messages", "Answers and notices for Slack and Telegram. A cleanup leaves those still to be sent."),
		},
	}
}

//nolint:funlen // one declaration after the other
func (s *Service) operations(ops *httpapi.Operations) {
	httpapi.AddSettings(ops, s.st, settings.Assistant, func() { kick(s.wake) })
	use, tags, byHand := httpapi.Can(identity.AssistantUse), []string{"Conversations"}, spaces.ByHand
	type textInput struct {
		Text    string   `json:"text" minLength:"1" maxLength:"20000"`
		FileIDs []string `json:"file_ids,omitempty" maxItems:"100" doc:"Files you uploaded, in this order"`
	}
	ops.Document(huma.Operation{OperationID: "get-conversation-file", Method: http.MethodGet, Path: "/conversations/{id}/files/{file}", Summary: "Download a file of a conversation", Tags: tags,
		Description: "Images are shown; everything else is a download.",
		Parameters:  []*huma.Param{{Name: "preview", In: "query", Description: "Of an image: a copy of at most 2000 pixels", Schema: &huma.Schema{Type: "boolean"}}},
	}, use, http.StatusOK, nil)
	httpapi.Add(ops, huma.Operation{OperationID: "list-conversations", Method: http.MethodGet, Path: "/conversations", Summary: "List conversations", Description: "Mine, and the shared threads I may read.", Tags: tags, Extensions: byHand()}, use,
		func(ctx context.Context, in *struct {
			Space string `query:"space" doc:"ID or slug"`
		}) (*httpapi.List[Conversation], error) {
			return httpapi.ListOf(s.list(ctx, in.Space))
		})
	show := func(ctx context.Context, id string) (*httpapi.Body[Thread], error) {
		_, c, err := s.opened(ctx, id)
		if err != nil {
			return nil, err
		}
		return httpapi.BodyOf(s.thread(ctx, c, false))
	}
	httpapi.Add(ops, huma.Operation{OperationID: "get-conversation", Method: http.MethodGet, Path: "/conversations/{id}", Summary: "Read a conversation", Tags: tags, Extensions: byHand()}, use,
		func(ctx context.Context, in *httpapi.ByID) (*httpapi.Body[Thread], error) { return show(ctx, in.ID) })
	httpapi.Add(ops, huma.Operation{OperationID: "start-conversation", Method: http.MethodPost, Path: "/conversations", Summary: "Start a conversation", Description: "Only you can read it.", Tags: tags, Extensions: byHand(), DefaultStatus: http.StatusCreated}, use,
		func(ctx context.Context, in *struct {
			Body struct {
				Text    string   `json:"text" minLength:"1" maxLength:"20000"`
				SpaceID string   `json:"space_id" doc:"ID or slug"`
				FileIDs []string `json:"file_ids,omitempty" maxItems:"100" doc:"Files you uploaded, in this order"`
			}
		}) (*httpapi.Body[Thread], error) {
			a, sp, _, err := s.spaces.Open(ctx, in.Body.SpaceID)
			if err != nil {
				return nil, err
			}
			id, err := s.post(ctx, a, sp.ID, "", in.Body.Text, in.Body.FileIDs)
			if err != nil {
				return nil, err
			}
			return show(ctx, id)
		})
	httpapi.Add(ops, huma.Operation{OperationID: "send-message", Method: http.MethodPost, Path: "/conversations/{id}/messages", Summary: "Continue a conversation", Tags: tags, Extensions: byHand()}, use,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body textInput
		}) (*httpapi.Body[Thread], error) {
			a, c, err := s.opened(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			if !c.Mine {
				return nil, apperr.New(apperr.CodeForbidden, "answer in %s, where this conversation is", c.Platform)
			}
			if _, err := s.post(ctx, a, c.SpaceID, c.ID, in.Body.Text, in.Body.FileIDs); err != nil {
				return nil, err
			}
			return show(ctx, c.ID)
		})
	httpapi.Add(ops, huma.Operation{OperationID: "cancel-answer", Method: http.MethodPost, Path: "/conversations/{id}/cancel", Summary: "Stop the answer being made", Description: "Also cancels the questions to the project's space, unless only those are to go.", Tags: tags, Extensions: byHand()}, use,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Question bool `query:"question" doc:"Cancel only the question to the project's space. An answer being made goes on."`
		}) (*struct{}, error) {
			_, c, err := s.opened(ctx, in.ID)
			if err == nil && !c.Mine {
				err = apperr.New(apperr.CodeForbidden, "this is not your conversation")
			}
			switch {
			case err != nil:
			case in.Question:
				err = s.cancelQuestions(ctx, c.ID)
			default:
				_, err = s.cancel(ctx, c.ID, "")
			}
			return nil, err
		})
	httpapi.Add(ops, huma.Operation{OperationID: "delete-conversation", Method: http.MethodDelete, Path: "/conversations/{id}", Summary: "Delete my conversation", Description: "Tasks proposed in it stay.", Tags: tags, Extensions: byHand()}, use,
		func(ctx context.Context, in *httpapi.ByID) (*struct{}, error) {
			a, c, err := s.opened(ctx, in.ID)
			if err == nil && !c.Mine {
				err = apperr.New(apperr.CodeForbidden, "this is not your conversation")
			}
			if err != nil {
				return nil, err
			}
			if _, err := s.cancel(ctx, c.ID, ""); err != nil {
				return nil, err
			}
			return nil, s.st.Tx(ctx, "conversation.delete", func(tx *sqlitedb.Tx) error {
				if _, err := tx.ExecContext(ctx, `DELETE FROM conversations WHERE id = ?`, c.ID); err != nil {
					return err
				}
				if err := files.Sweep(ctx, tx); err != nil {
					return err
				}
				return s.st.Record(ctx, tx, store.Change{Kind: "conversation", Action: "delete", ID: c.ID, Owner: a.UserID, Space: c.SpaceID})
			})
		})
	httpapi.Add(ops, huma.Operation{OperationID: "inspect-conversation", Method: http.MethodPost, Path: "/conversations/{id}/inspect", Summary: "Read anybody's conversation to find a fault",
		Description: "The reason goes to the audit log.", Tags: tags, Extensions: byHand()}, httpapi.Can(identity.ConversationsInspect),
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body struct {
				Reason string `json:"reason" minLength:"5" maxLength:"500"`
			}
		}) (*httpapi.Body[Thread], error) {
			c, err := s.load(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			if err := s.st.Tx(ctx, "conversation.inspect", func(tx *sqlitedb.Tx) error {
				return s.st.Record(ctx, tx, store.Change{Kind: "conversation", Action: "inspect", ID: c.ID, Details: map[string]any{"reason": in.Body.Reason, "private": c.Private}})
			}); err != nil {
				return nil, err
			}
			return httpapi.BodyOf(s.thread(ctx, c, true))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "ask-space", Method: http.MethodPost, Path: "/spaces/{id}/ask", Summary: "Ask the assistant about a space",
		Description: "Waits for the answer. The assistant can propose tasks when asked to; a person reviews them. It may also ask the project's space, which answers later: then question names what get_space_question reads.", Tags: tags}, use,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Body struct {
				Question string `json:"question" minLength:"1" maxLength:"20000"`
			}
		}) (*httpapi.Body[AskAnswer], error) {
			a, sp, acc, err := s.spaces.Open(ctx, in.ID)
			if err == nil && acc.Level == spaces.Disabled {
				err = apperr.New(apperr.CodeForbidden, "the assistant is not available to you in %s", sp.Name)
			}
			if err != nil {
				return nil, err
			}
			return httpapi.BodyOf(s.ask(ctx, a, sp.ID, in.Body.Question))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-space-question", Method: http.MethodGet, Path: "/spaces/{id}/questions/{question}", Summary: "Read a question to a project's space",
		Description: "Of a question your account asked: its state, and the answer when there is one.", Tags: tags}, use,
		func(ctx context.Context, in *struct {
			httpapi.ByID
			Question string `path:"question"`
		}) (*httpapi.Body[SpaceQuestion], error) {
			return httpapi.BodyOf(s.question(ctx, in.ID, in.Question))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-spaceman-asking", Method: http.MethodGet, Path: "/spaceman/asking", Summary: "Check the token for asking projects' spaces",
		Description: "Asks SpaceMan nothing: an empty question shows whether the token may ask.", Tags: []string{"Spaces"}, Extensions: byHand()}, httpapi.Can(identity.SpacesManage),
		func(ctx context.Context, _ *struct{}) (*httpapi.Body[AskingStatus], error) {
			return httpapi.BodyOf(s.askingStatus(ctx))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "get-assistant-status", Method: http.MethodGet, Path: "/assistant", Summary: "How the assistant is doing", Tags: tags, Extensions: byHand()}, httpapi.Can(identity.SettingsRead),
		func(ctx context.Context, _ *struct{}) (*httpapi.Body[AssistantStatus], error) {
			cfg, err := settings.Assistant.Get(ctx, s.st.Read())
			out := AssistantStatus{Enabled: cfg.Enabled}
			if err == nil {
				err = s.st.Read().QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE state = 'failed'), count(*) FILTER (WHERE state IN ('queued', 'running')), coalesce(sum(cost_usd), 0)
					FROM invocations WHERE created_at > ?`, time.Now().Add(-24*time.Hour).UnixMilli()).Scan(&out.Requests, &out.Failed, &out.Waiting, &out.CostUSD)
			}
			return httpapi.BodyOf(out, err)
		})
	httpapi.Add(ops, huma.Operation{OperationID: "test-assistant", Method: http.MethodPost, Path: "/assistant/test", Summary: "Try the assistant with one tiny question", Tags: tags, Extensions: byHand()}, httpapi.Can(identity.SettingsManage),
		func(ctx context.Context, _ *struct{}) (*httpapi.Body[TestAnswer], error) {
			return httpapi.BodyOf(s.try(ctx))
		})

	notices := []string{"Notifications"}
	httpapi.Add(ops, huma.Operation{OperationID: "list-notifications", Method: http.MethodGet, Path: "/notifications", Summary: "List my notifications", Tags: notices, Extensions: byHand()}, httpapi.Can(identity.TasksRead),
		func(ctx context.Context, _ *struct{}) (*httpapi.List[Notification], error) {
			a, err := spaces.Caller(ctx)
			if err != nil {
				return nil, err
			}
			return httpapi.ListOf(s.notifications(ctx, a.UserID))
		})
	httpapi.Add(ops, huma.Operation{OperationID: "read-notifications", Method: http.MethodPost, Path: "/notifications/read", Summary: "Mark my notifications as read", Tags: notices, Extensions: byHand()}, httpapi.Can(identity.TasksRead),
		func(ctx context.Context, _ *struct{}) (*struct{}, error) {
			a, err := spaces.Caller(ctx)
			if err != nil {
				return nil, err
			}
			_, err = s.st.Write().ExecContext(ctx, `UPDATE notifications SET read_at = ? WHERE user_id = ? AND read_at IS NULL`, time.Now().UnixMilli(), a.UserID)
			return nil, err
		})
}
