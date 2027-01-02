// Package discordtest is a stand-in for Discord: the calls of the API the bot
// uses, the gateway with its sessions, and the file host. It is written from
// Discord's documentation; passing against it is no proof that Discord agrees.
package discordtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/aurimasniekis/go-spacemate/internal/discord"
)

// Who is there.
const (
	App = "100000000000000001"
	Bot = "100000000000000002"
	// Token is the one it accepts.
	Token = "made-up-token-for-tests.no-real.this-is-not-a-real-discord-token" //nolint:gosec // made up
	// Role is the bot's own role on every server.
	Role = "100000000000000003"
)

const contentFlag = 1 << 18

// Sent is what the bot posted.
type Sent struct {
	// Via is "post", "answer" or "follow"; the last two answer a command.
	Via, Channel, ID string
	discord.Post
	// Files are the contents that came with it.
	Files []string
}

type refusal struct {
	status, code int
	after        float64
	times        int // -1: always
}

type event struct {
	seq  int64
	name string
	data json.RawMessage
}

type session struct {
	id      string
	intents int
	seq     int64
	events  []event
	conn    *websocket.Conn
	sent    bool // READY or RESUMED was
}

type content struct {
	b        []byte
	status   int
	redirect string
}

// Server is the stand-in.
type Server struct {
	srv *httptest.Server
	tb  testing.TB

	mu       sync.Mutex
	n        uint64
	guilds   map[string]discord.Guild
	channels map[string]discord.Channel
	messages map[string][]discord.Message
	// reactions are those of the bot, by channel and message.
	reactions map[string][]string
	nonces    map[string]string // to the message's ID
	reads     bool
	left      int
	reset     time.Duration
	refusals  map[string]*refusal
	calls     map[string]int
	sent      []Sent
	commands  []discord.Command
	pending   map[string]bool // interaction tokens; true: deferred
	flags     map[string]int  // of the first response
	slow      chan struct{}
	lag       map[string]time.Duration
	held      map[string]chan struct{}
	lost      map[string]int
	noFiles   [2]int // the status and code that refuse files
	contents  map[string]*content
	fetched   map[string]int
	leaked    []string

	sessions   map[string]*session
	current    *session
	identified int
	resumed    int
	refuseAll  bool
	noAck      bool
	beats      time.Duration
}

// New starts it for a test.
func New(tb testing.TB) *Server {
	tb.Helper()
	s := &Server{tb: tb, guilds: map[string]discord.Guild{}, channels: map[string]discord.Channel{}, messages: map[string][]discord.Message{}, reactions: map[string][]string{}, nonces: map[string]string{}, reads: true, left: 1000, reset: time.Hour,
		refusals: map[string]*refusal{}, lag: map[string]time.Duration{}, held: map[string]chan struct{}{}, lost: map[string]int{}, calls: map[string]int{}, pending: map[string]bool{}, flags: map[string]int{}, contents: map[string]*content{}, fetched: map[string]int{}, sessions: map[string]*session{}, beats: 40 * time.Second}
	s.srv = httptest.NewServer(s)
	tb.Cleanup(func() { s.Drop(0); s.srv.Close() })
	return s
}

// URL is the address of the API.
func (s *Server) URL() string { return s.srv.URL + "/api" }

func (s *Server) lock() func() { s.mu.Lock(); return s.mu.Unlock }

const epoch = 1_420_070_400_000

// ID makes an ID of a time.
func ID(at time.Time, n uint64) string {
	return strconv.FormatUint(uint64(at.UnixMilli()-epoch)<<22|n, 10)
}

func (s *Server) next() string {
	s.n++
	return ID(time.Now(), s.n)
}

// Next returns a new ID.
func (s *Server) Next() string { defer s.lock()(); return s.next() }

// Guild adds a server.
func (s *Server) Guild(id, name string) {
	defer s.lock()()
	g := discord.Guild{ID: id, Name: name, Roles: []discord.Role{{ID: Role, Name: "SpaceMate"}, {ID: "77", Name: "Designers"}}}
	g.Roles[0].Tags.BotID = Bot
	s.guilds[id] = g
}

// Channel adds a channel, or a thread when parent is set. A kind of 0 is a text
// channel, 11 a public thread, 15 a forum.
func (s *Server) Channel(id, guild, name string, kind int, parent string) {
	defer s.lock()()
	s.channels[id] = discord.Channel{ID: id, GuildID: guild, Name: name, Type: kind, ParentID: parent}
}

// Reads turns the Message Content Intent on or off.
func (s *Server) Reads(on bool) { defer s.lock()(); s.reads = on }

// Starts sets how many new sessions are left.
func (s *Server) Starts(left int, reset time.Duration) {
	defer s.lock()()
	s.left, s.reset = left, reset
}

// Beats sets how often the bot has to send heartbeats, and whether they are
// answered.
func (s *Server) Beats(every time.Duration, answered bool) {
	defer s.lock()()
	s.beats, s.noAck = every, !answered
}

// Fail makes calls fail the next times: a method and the end of a path, such
// as "POST /threads". A negative number: until Fail with 0.
func (s *Server) Fail(call string, status, code, times int) {
	defer s.lock()()
	s.refusals[call] = &refusal{status: status, code: code, times: times}
}

// Limit answers the next call with 429 and this many seconds.
func (s *Server) Limit(call string, seconds float64) {
	defer s.lock()()
	s.refusals[call] = &refusal{status: http.StatusTooManyRequests, after: seconds, times: 1}
}

// Slow makes calls take that long: a method and the end of a path, as in Fail;
// 0 ends that.
func (s *Server) Slow(call string, d time.Duration) {
	defer s.lock()()
	s.lag[call] = d
}

// FailFiles makes every message with files fail.
func (s *Server) FailFiles(status, code int) { defer s.lock()(); s.noFiles = [2]int{status, code} }

// Lose does the next such call, as in Fail, and breaks the connection before the
// answer.
func (s *Server) Lose(call string) { defer s.lock()(); s.lost[call]++ }

// HoldCalls makes calls wait until release is called: a method and the end of
// a path, as in Fail.
func (s *Server) HoldCalls(call string) (release func()) {
	defer s.lock()()
	c := make(chan struct{})
	s.held[call] = c
	return sync.OnceFunc(func() { close(c) })
}

// Hold keeps the bot's first responses to commands waiting until release is
// called.
func (s *Server) Hold() (release func()) {
	defer s.lock()()
	c := make(chan struct{})
	s.slow = c
	return sync.OnceFunc(func() { close(c) })
}

// Name is that of a channel or thread; empty: there is none.
func (s *Server) Name(id string) string { defer s.lock()(); return s.channels[id].Name }

// Sent returns what the bot posted.
func (s *Server) Sent() []Sent { defer s.lock()(); return slices.Clone(s.sent) }

// Commands returns what the bot declared.
func (s *Server) Commands() []discord.Command { defer s.lock()(); return slices.Clone(s.commands) }

// Calls counts the calls that end like that, as in Fail.
func (s *Server) Calls(call string) (n int) {
	defer s.lock()()
	for c, k := range s.calls {
		if matches(c, call) {
			n += k
		}
	}
	return n
}

func matches(call, pattern string) bool {
	method, end, _ := strings.Cut(pattern, " ")
	return strings.HasPrefix(call, method+" ") && strings.HasSuffix(call, end)
}

// Sessions says how often the bot started a session and how often it went on
// with one.
func (s *Server) Sessions() (identified, resumed int) {
	defer s.lock()()
	return s.identified, s.resumed
}

// Connected reports whether the bot is.
func (s *Server) Connected() bool {
	defer s.lock()()
	return s.current != nil && s.current.conn != nil && s.current.sent
}

// Drop ends the connection with a code; 0: without one.
func (s *Server) Drop(code int) {
	defer s.lock()()
	if s.current == nil || s.current.conn == nil {
		return
	}
	if code != 0 {
		_ = s.current.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, "said by the test"), time.Now().Add(time.Second))
	}
	_ = s.current.conn.Close()
	s.current.conn = nil
}

// AskToReconnect sends the operation Reconnect.
func (s *Server) AskToReconnect() {
	defer s.lock()()
	if s.current != nil && s.current.conn != nil {
		_ = s.current.conn.WriteJSON(map[string]any{"op": 7, "d": nil})
	}
}

// Forget ends all sessions, as Discord does after some minutes.
func (s *Server) Forget() { defer s.lock()(); s.sessions = map[string]*session{} }

// Refuse makes the gateway refuse the token.
func (s *Server) Refuse() { defer s.lock()(); s.refuseAll = true }

// Leaked are the requests to the file host that had a token.
func (s *Server) Leaked() []string { defer s.lock()(); return slices.Clone(s.leaked) }

// Upload adds a file, which a message can name then.
func (s *Server) Upload(id, name string, b []byte) discord.Attachment {
	defer s.lock()()
	s.contents[id] = &content{b: b}
	return discord.Attachment{ID: id, Name: name, Size: int64(len(b)), URL: s.srv.URL + "/attachments/" + id + "/" + name + "?ex=1&hm=signed-" + id}
}

// Expire makes a file answer with a status.
func (s *Server) Expire(id string, status int) { defer s.lock()(); s.contents[id].status = status }

// Redirect sends whoever fetches a file elsewhere.
func (s *Server) Redirect(id, to string) { defer s.lock()(); s.contents[id].redirect = to }

// Fetched counts the downloads of a file.
func (s *Server) Fetched(id string) int { defer s.lock()(); return s.fetched[id] }

// Person makes an author.
func Person(id, name string) discord.User {
	return discord.User{ID: id, Username: strings.ToLower(name), Global: name}
}

// Say adds a message to a channel or thread, without telling the bot, and
// returns it with an ID. Mentions of the bot in its text count as such.
func (s *Server) Say(channel string, m discord.Message) discord.Message {
	defer s.lock()()
	return s.say(channel, m)
}

func (s *Server) say(channel string, m discord.Message) discord.Message {
	if m.ID == "" {
		m.ID = s.next()
	}
	m.ChannelID, m.GuildID = channel, s.channels[channel].GuildID
	if strings.Contains(m.Content, "<@"+Bot+">") {
		m.Mentions = append(m.Mentions, discord.User{ID: Bot, Username: "spacemate", Bot: true})
	}
	if strings.Contains(m.Content, "<@&"+Role+">") {
		m.MentionRoles = append(m.MentionRoles, Role)
	}
	s.messages[channel] = append(s.messages[channel], m)
	slices.SortStableFunc(s.messages[channel], func(a, b discord.Message) int { return discord.Compare(a.ID, b.ID) })
	return m
}

// Tell says something and sends the event.
func (s *Server) Tell(channel string, m discord.Message) discord.Message {
	defer s.lock()()
	m = s.say(channel, m)
	s.dispatch("MESSAGE_CREATE", s.seen(m, true))
	return m
}

// Reactions are those the bot has on a message.
func (s *Server) Reactions(channel, message string) []string {
	defer s.lock()()
	return slices.Clone(s.reactions[channel+"/"+message])
}

// Delete removes a message.
func (s *Server) Delete(channel, id string) {
	defer s.lock()()
	s.messages[channel] = slices.DeleteFunc(s.messages[channel], func(m discord.Message) bool { return m.ID == id })
}

// Event sends any event.
func (s *Server) Event(name string, data any) { defer s.lock()(); s.dispatch(name, data) }

// seen is a message as the bot gets it: without the intent the content of most
// is empty. Only the gateway says the server.
func (s *Server) seen(m discord.Message, live bool) discord.Message {
	mentioned := slices.ContainsFunc(m.Mentions, func(u discord.User) bool { return u.ID == Bot })
	if direct := s.channels[m.ChannelID].GuildID == ""; !s.reads && !direct && !mentioned && m.Author.ID != Bot {
		m.Content, m.Attachments, m.Forwarded = "", nil, nil
	}
	if !live {
		m.GuildID = ""
	}
	if m.Referenced != nil {
		r := s.seen(*m.Referenced, false)
		m.Referenced = &r
	}
	return m
}

// Slash sends the command and returns the interaction. id is empty for a new
// one.
func (s *Server) Slash(channel string, who discord.User, text, id string) (token string) {
	return s.interact(channel, who, id, map[string]any{"id": "1", "name": "spacemate", "type": 1, "options": []map[string]any{{"name": "text", "type": 3, "value": text}}})
}

// Shortcut sends the entry in the menu of a message.
func (s *Server) Shortcut(channel string, who discord.User, m discord.Message) (token string) {
	m.GuildID = ""
	return s.interact(channel, who, "", map[string]any{"id": "2", "name": "Create a task", "type": 3, "target_id": m.ID, "resolved": map[string]any{"messages": map[string]any{m.ID: m}}})
}

func (s *Server) interact(channel string, who discord.User, id string, data map[string]any) string {
	defer s.lock()()
	if id == "" {
		id = s.next()
	}
	token := "interaction-secret-" + id
	ch := s.channels[channel]
	i := map[string]any{"id": id, "application_id": App, "type": 2, "token": token, "channel_id": channel, "data": data,
		"channel": map[string]any{"id": ch.ID, "name": ch.Name, "type": ch.Type, "parent_id": ch.ParentID}}
	if ch.GuildID == "" {
		i["user"], i["context"] = who, 1
	} else {
		i["guild_id"], i["member"], i["context"] = ch.GuildID, map[string]any{"user": who}, 0
	}
	s.pending[token] = false
	s.dispatch("INTERACTION_CREATE", i)
	return token
}

// Deferred reports whether the bot said in time that a command arrived, and
// that only its person sees the answer.
func (s *Server) Deferred(token string) bool {
	defer s.lock()()
	return s.pending[token] && s.flags[token] == discord.Ephemeral
}

func (s *Server) dispatch(name string, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		s.tb.Error(err)
		return
	}
	x := s.current
	if x == nil {
		return // nobody was ever there
	}
	x.seq++
	e := event{x.seq, name, b}
	x.events = append(x.events, e)
	if x.conn != nil && x.sent {
		x.write(e)
	}
}

func (x *session) write(e event) {
	_ = x.conn.WriteJSON(map[string]any{"op": 0, "s": e.seq, "t": e.name, "d": e.data})
}

func (s *Server) socket(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	c, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = c.Close() }()
	s.mu.Lock()
	_ = c.WriteJSON(map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": s.beats.Milliseconds()}})
	s.mu.Unlock()
	var x *session
	for {
		var in struct {
			Op   int             `json:"op"`
			Data json.RawMessage `json:"d"`
		}
		if c.ReadJSON(&in) != nil {
			s.mu.Lock()
			if x != nil && x.conn == c {
				x.conn = nil
			}
			s.mu.Unlock()
			return
		}
		s.mu.Lock()
		switch in.Op {
		case 1:
			if !s.noAck {
				_ = c.WriteJSON(map[string]any{"op": 11})
			}
		case 2, 6:
			x = s.greet(c, in.Op, in.Data)
		}
		s.mu.Unlock()
	}
}

func (s *Server) greet(c *websocket.Conn, op int, data json.RawMessage) *session {
	closing := func(code int) *session {
		_ = c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(time.Second))
		return nil
	}
	var in struct {
		Token   string `json:"token"`
		Intents int    `json:"intents"`
		Session string `json:"session_id"`
		Seq     int64  `json:"seq"`
	}
	_ = json.Unmarshal(data, &in)
	if in.Token != Token || s.refuseAll {
		return closing(4004)
	}
	if op == 6 {
		x := s.sessions[in.Session]
		if x == nil {
			_ = c.WriteJSON(map[string]any{"op": 9, "d": false})
			return nil
		}
		s.resumed++
		x.conn, x.sent, s.current = c, true, x
		for _, e := range x.events {
			if e.seq > in.Seq {
				x.write(e)
			}
		}
		x.seq++
		e := event{x.seq, "RESUMED", json.RawMessage("null")}
		x.events = append(x.events, e)
		x.write(e)
		return x
	}
	if in.Intents&discord.MessageContent != 0 && !s.reads {
		return closing(4014)
	}
	s.identified++
	s.left--
	x := &session{id: "session-" + s.next(), intents: in.Intents, conn: c, sent: true}
	s.sessions[x.id], s.current = x, x
	s.dispatch("READY", map[string]any{"session_id": x.id, "resume_gateway_url": s.gateway(), "user": map[string]any{"id": Bot}})
	return x
}

// Sequence is the number of the newest event.
func (s *Server) Sequence() int64 { defer s.lock()(); return s.current.seq }

// Intents are those of the newest session.
func (s *Server) Intents() int {
	defer s.lock()()
	if s.current == nil {
		return 0
	}
	return s.current.intents
}

func (s *Server) gateway() string { return strings.Replace(s.srv.URL, "http", "ws", 1) + "/gateway" }

func (s *Server) file(w http.ResponseWriter, r *http.Request, id string) {
	s.mu.Lock()
	s.fetched[id]++
	if r.Header.Get("Authorization") != "" {
		s.leaked = append(s.leaked, r.URL.Path)
	}
	c := s.contents[id]
	s.mu.Unlock()
	switch {
	case c == nil || r.URL.Query().Get("hm") != "signed-"+id:
		w.WriteHeader(http.StatusNotFound)
	case c.redirect != "":
		http.Redirect(w, r, c.redirect, http.StatusFound)
	case c.status != 0:
		w.WriteHeader(c.status)
	default:
		_, _ = w.Write(c.b)
	}
}

type answer struct {
	w    http.ResponseWriter
	lost bool
}

func (a answer) ok(v any) {
	if a.lost {
		panic(http.ErrAbortHandler)
	}
	a.w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(a.w).Encode(v)
}

func (a answer) refuse(status, code int, after float64) {
	a.w.Header().Set("Content-Type", "application/json")
	if after > 0 {
		a.w.Header().Set("Retry-After", fmt.Sprint(after))
	}
	a.w.WriteHeader(status)
	_ = json.NewEncoder(a.w).Encode(map[string]any{"code": code, "message": "said by the test", "retry_after": after})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/gateway" {
		s.socket(w, r)
		return
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, "/attachments/"); ok {
		id, _, _ := strings.Cut(rest, "/")
		s.file(w, r, id)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api")
	call := r.Method + " " + path
	p := strings.Split(strings.Trim(path, "/"), "/")
	if len(p) == 4 && p[0] == "interactions" {
		s.mu.Lock()
		slow := s.slow
		s.mu.Unlock()
		if slow != nil {
			select {
			case <-slow:
			case <-r.Context().Done():
				return
			}
		}
	}
	s.mu.Lock()
	var held chan struct{}
	for pattern, c := range s.held {
		if matches(call, pattern) {
			held = c
		}
	}
	s.mu.Unlock()
	if held != nil {
		select {
		case <-held:
		case <-r.Context().Done():
			return
		}
	}
	s.mu.Lock()
	var lag time.Duration
	for pattern, d := range s.lag {
		if d > 0 && matches(call, pattern) {
			lag = d
		}
	}
	s.mu.Unlock()
	if lag > 0 {
		select {
		case <-time.After(lag):
		case <-r.Context().Done():
			return
		}
	}
	defer s.lock()()
	s.calls[call]++
	a := answer{w: w}
	for pattern := range s.lost {
		if s.lost[pattern] > 0 && matches(call, pattern) {
			s.lost[pattern]--
			a.lost = true
		}
	}
	if !strings.HasPrefix(r.Header.Get("User-Agent"), "DiscordBot (") {
		s.tb.Errorf("%s without the name of the bot", r.Method)
	}
	if p[0] != "interactions" && p[0] != "webhooks" && r.Header.Get("Authorization") != "Bot "+Token {
		a.refuse(http.StatusUnauthorized, 0, 0)
		return
	}
	for pattern, f := range s.refusals {
		if f.times != 0 && matches(call, pattern) {
			f.times--
			a.refuse(f.status, f.code, f.after)
			return
		}
	}
	var post discord.Post
	switch {
	case call == "GET /applications/@me":
		flags := 0
		if s.reads {
			flags = contentFlag
		}
		a.ok(discord.Application{ID: App, Name: "SpaceMate", Flags: int64(flags)})
	case call == "GET /users/@me":
		a.ok(discord.User{ID: Bot, Username: "spacemate", Bot: true})
	case call == "PUT /applications/"+App+"/commands":
		_ = json.NewDecoder(r.Body).Decode(&s.commands)
		a.ok(s.commands)
	case call == "GET /gateway/bot":
		a.ok(map[string]any{"url": s.gateway(), "shards": 1, "session_start_limit": map[string]any{"total": 1000, "remaining": s.left, "reset_after": s.reset.Milliseconds(), "max_concurrency": 1}})
	case r.Method == "GET" && p[0] == "guilds" && len(p) == 2:
		if g, ok := s.guilds[p[1]]; ok {
			a.ok(g)
			return
		}
		a.refuse(http.StatusNotFound, 10004, 0)
	case call == "POST /users/@me/channels":
		var in struct {
			To string `json:"recipient_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		id := Direct(in.To)
		s.channels[id] = discord.Channel{ID: id, Type: 1}
		a.ok(s.channels[id])
	case p[0] == "channels":
		s.inChannel(a, r, p)
	case p[0] == "interactions" && len(p) == 4:
		var in struct {
			Type int
			Data struct{ Flags int }
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if _, known := s.pending[p[2]]; !known || in.Type != 5 {
			a.refuse(http.StatusNotFound, 10062, 0)
			return
		}
		s.pending[p[2]], s.flags[p[2]] = true, in.Data.Flags
		w.WriteHeader(http.StatusNoContent)
	case p[0] == "webhooks" && len(p) >= 3 && p[1] == App:
		if !s.pending[p[2]] {
			a.refuse(http.StatusNotFound, 10015, 0)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&post)
		via := "follow"
		if r.Method == "PATCH" {
			via = "answer"
		}
		s.sent = append(s.sent, Sent{Via: via, Post: post})
		a.ok(map[string]any{"id": s.next()})
	default:
		s.tb.Errorf("an unknown call: %s", call)
		a.refuse(http.StatusNotFound, 0, 0)
	}
}

var errTooLarge = errors.New("too large") //nolint:gochecknoglobals // sentinel

// body reads a new message and the contents of its files.
func body(r *http.Request, post *discord.Post) (with []string, err error) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		return nil, json.NewDecoder(r.Body).Decode(post)
	}
	const most = 25 << 20
	if err := r.ParseMultipartForm(most); err != nil { //nolint:gosec // only tests call this
		return nil, err
	}
	if err := json.Unmarshal([]byte(r.FormValue("payload_json")), post); err != nil {
		return nil, err
	}
	size := 0
	for _, a := range post.Attachments {
		f, h, err := r.FormFile(fmt.Sprintf("files[%d]", a.ID))
		if err != nil || h.Filename != a.Name {
			return nil, errors.Join(err, errors.New("a file without a name or a content"))
		}
		b, err := io.ReadAll(f)
		if err != nil {
			return nil, err
		}
		if size += len(b); len(b) > 20<<20 || size > most {
			return nil, errTooLarge
		}
		with = append(with, string(b))
	}
	if len(with) > 10 {
		return nil, errors.New("too many files")
	}
	return with, nil
}

func attached(url string, list []discord.NewAttachment) (out []discord.Attachment) {
	for _, a := range list {
		out = append(out, discord.Attachment{ID: fmt.Sprint(a.ID), Name: a.Name, URL: url + "/attachments/none"})
	}
	return out
}

// Direct is the channel of the direct messages with a user.
func Direct(user string) string { return "9" + user }

func (s *Server) inChannel(a answer, r *http.Request, p []string) {
	ch, ok := s.channels[p[1]]
	if !ok {
		a.refuse(http.StatusNotFound, discord.UnknownChannel, 0)
		return
	}
	find := func(id string) (discord.Message, bool) {
		i := slices.IndexFunc(s.messages[ch.ID], func(m discord.Message) bool { return m.ID == id })
		if i < 0 {
			return discord.Message{}, false
		}
		return s.messages[ch.ID][i], true
	}
	switch {
	case r.Method == "GET" && len(p) == 2:
		a.ok(ch)
	case len(p) == 7 && p[4] == "reactions" && p[6] == "@me" && (r.Method == "PUT" || r.Method == "DELETE"):
		if _, ok := find(p[3]); !ok {
			a.refuse(http.StatusNotFound, discord.UnknownMessage, 0)
			return
		}
		at := ch.ID + "/" + p[3]
		s.reactions[at] = slices.DeleteFunc(s.reactions[at], func(e string) bool { return e == p[5] })
		if r.Method == "PUT" {
			s.reactions[at] = append(s.reactions[at], p[5])
		}
		a.w.WriteHeader(http.StatusNoContent)
	case r.Method == "POST" && p[2] == "typing":
		a.w.WriteHeader(http.StatusNoContent)
	case r.Method == "GET" && len(p) == 4:
		m, ok := find(p[3])
		if !ok {
			a.refuse(http.StatusNotFound, discord.UnknownMessage, 0)
			return
		}
		a.ok(s.seen(m, false))
	case r.Method == "GET" && p[2] == "messages":
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		// An empty ID is no ID.
		if limit < 1 || limit > 100 || r.URL.Query().Has("before") && r.URL.Query().Get("before") == "" {
			a.refuse(http.StatusBadRequest, 50035, 0)
			return
		}
		list := []discord.Message{}
		for _, m := range slices.Backward(s.messages[ch.ID]) {
			if before := r.URL.Query().Get("before"); len(list) < limit && (before == "" || discord.Compare(m.ID, before) < 0) {
				list = append(list, s.seen(m, false))
			}
		}
		a.ok(list)
	case r.Method == "POST" && len(p) == 5 && p[4] == "threads":
		var in struct{ Name string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		m, ok := find(p[3])
		switch _, there := s.channels[p[3]]; {
		case there:
			a.refuse(http.StatusBadRequest, discord.ThreadExists, 0)
			return
		case !ok:
			a.refuse(http.StatusNotFound, discord.UnknownMessage, 0)
			return
		case in.Name == "" || len([]rune(in.Name)) > 100:
			a.refuse(http.StatusBadRequest, 50035, 0)
			return
		}
		s.channels[m.ID] = discord.Channel{ID: m.ID, GuildID: ch.GuildID, Name: in.Name, Type: 11, ParentID: ch.ID}
		s.messages[m.ID] = []discord.Message{{ID: s.next(), ChannelID: m.ID, GuildID: ch.GuildID, Type: discord.ThreadStarter, Author: m.Author, Referenced: &m}}
		a.ok(s.channels[m.ID])
	case r.Method == "POST" && p[2] == "messages":
		var post discord.Post
		with, err := body(r, &post)
		if errors.Is(err, errTooLarge) {
			a.refuse(http.StatusRequestEntityTooLarge, discord.TooLarge, 0)
			return
		}
		if len(with) > 0 && s.noFiles[0] != 0 {
			a.refuse(s.noFiles[0], s.noFiles[1], 0)
			return
		}
		if err != nil || post.Content == "" && len(with) == 0 || len([]rune(post.Content)) > 2000 || len(post.Nonce) > 25 {
			a.refuse(http.StatusBadRequest, 50035, 0)
			return
		}
		if post.Reply != nil && post.Reply.MustExist {
			if _, ok := find(post.Reply.MessageID); !ok {
				a.refuse(http.StatusBadRequest, 50035, 0)
				return
			}
		}
		if id := s.nonces[post.Nonce]; id != "" && post.Enforce {
			m, _ := find(id)
			a.ok(m)
			return
		}
		m := s.say(ch.ID, discord.Message{Author: discord.User{ID: Bot, Username: "spacemate", Bot: true}, Content: post.Content, Attachments: attached(s.srv.URL, post.Attachments)})
		if post.Enforce {
			s.nonces[post.Nonce] = m.ID
		}
		s.sent = append(s.sent, Sent{"post", ch.ID, m.ID, post, with})
		s.dispatch("MESSAGE_CREATE", s.seen(m, true)) // the bot hears itself too
		a.ok(m)
	default:
		s.tb.Errorf("an unknown call: %s %s", r.Method, r.URL.Path)
		a.refuse(http.StatusNotFound, 0, 0)
	}
}
