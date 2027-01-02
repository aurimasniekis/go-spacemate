// Package slacktest is a stand-in for Slack: the methods of the Web API the
// bot uses and a Socket Mode connection. It is written from Slack's
// documentation; passing against it is no proof that Slack agrees.
package slacktest

import (
	"encoding/json"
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
)

// Who is there.
const (
	Team = "T0001"
	Bot  = "UBOT"
)

// Tokens it accepts.
const (
	BotToken = "xoxb-0000000000-good"
	AppToken = "xapp-0000000000-good"
)

// Msg is a message in a channel.
type Msg struct {
	User   string `json:"user,omitempty"`
	BotID  string `json:"bot_id,omitempty"`
	Text   string `json:"text"`
	TS     string `json:"ts"`
	Thread string `json:"thread_ts,omitempty"`
	Sub    string `json:"subtype,omitempty"`
	Files  []File `json:"files,omitempty"`
}

// File is a file of a message, as Slack describes it.
type File struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Size     int    `json:"size"`
	Mode     string `json:"mode,omitempty"`
	External bool   `json:"is_external,omitempty"`
	URL      string `json:"url_private_download,omitempty"`
}

type content struct {
	b        []byte
	redirect string
	failures int           // how often it answers 503 first
	hold     chan struct{} // answers when it is closed
}

// Post is what the bot sent.
type Post struct {
	Method, Channel, User, Text, Thread, Broadcast string
	TS                                             string // of the message in Slack
	// Files are what it shows, with their content by ID in Content.
	Files []File
}

type email struct {
	address   string
	confirmed bool
}

// Server is the stand-in.
type Server struct {
	srv  *httptest.Server
	mu   sync.Mutex
	conn *websocket.Conn
	acks map[string]chan bool
	n    int

	channels map[string][]Msg
	names    map[string]string
	foreign  map[string]bool
	robots   map[string]bool
	emails   map[string]email
	posts    []Post
	calls    map[string]int
	// reactions are those of the bot, by channel and message.
	reactions map[string][]string
	// PageSize is how many messages conversations.replies returns at once.
	PageSize int
	// Fail answers a method with an error, such as "missing_scope".
	fail map[string]string
	// limit answers a method once with 429.
	limit map[string]int
	slow  map[string]time.Duration
	held  map[string]chan struct{}
	// Scopes is what the bot was allowed.
	Scopes   string
	contents map[string]*content
	fetched  map[string]int
	// uploads are the files the bot began to upload, and lost what answers get
	// lost after the call was done.
	uploads map[string]*File
	lost    map[string]int
}

// New starts it for a test.
func New(tb testing.TB) *Server {
	tb.Helper()
	s := Start()
	tb.Cleanup(s.Close)
	return s
}

// Start starts it for whoever closes it, such as the demo.
func Start() *Server {
	s := &Server{acks: map[string]chan bool{}, channels: map[string][]Msg{}, names: map[string]string{}, foreign: map[string]bool{}, robots: map[string]bool{}, emails: map[string]email{}, calls: map[string]int{}, reactions: map[string][]string{}, PageSize: 200,
		fail: map[string]string{}, slow: map[string]time.Duration{}, held: map[string]chan struct{}{}, limit: map[string]int{}, contents: map[string]*content{}, fetched: map[string]int{}, uploads: map[string]*File{}, lost: map[string]int{},
		Scopes: "app_mentions:read,chat:write,users:read,channels:history,files:read,files:write,reactions:read"}
	s.srv = httptest.NewServer(s)
	return s
}

// Close ends it.
func (s *Server) Close() {
	s.Drop()
	s.srv.Close()
}

// URL is the address of the API.
func (s *Server) URL() string { return s.srv.URL + "/api/" }

// Person adds a user.
func (s *Server) Person(id, name string, foreign bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.names[id], s.foreign[id] = name, foreign
}

// Email sets the address of a user.
func (s *Server) Email(id, address string, confirmed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emails[id] = email{address, confirmed}
}

// Say adds a message to a channel without telling the bot.
func (s *Server) Say(channel string, m Msg) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channels[channel] = append(s.channels[channel], m)
}

// Upload adds a file, which a message can name then.
func (s *Server) Upload(id, name string, b []byte) File {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.contents[id] = &content{b: b}
	return File{ID: id, Name: name, Size: len(b), URL: s.srv.URL + "/files/" + id}
}

// Redirect sends whoever fetches a file to another address.
func (s *Server) Redirect(id, to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.contents[id].redirect = to
}

// Break makes the next n downloads of a file fail.
func (s *Server) Break(id string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.contents[id].failures = n
}

// Hold makes the downloads of a file wait until release is called.
func (s *Server) Hold(id string) (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := make(chan struct{})
	s.contents[id].hold = c
	return sync.OnceFunc(func() { close(c) })
}

// Fetched counts the downloads of a file.
func (s *Server) Fetched(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetched[id]
}

func (s *Server) file(w http.ResponseWriter, r *http.Request, id string) {
	s.mu.Lock()
	s.fetched[id]++
	c := s.contents[id]
	var now content
	if c != nil {
		now = *c
		if c.failures > 0 {
			c.failures--
		}
	}
	s.mu.Unlock()
	switch {
	case r.Header.Get("Authorization") != "Bearer "+BotToken:
		w.WriteHeader(http.StatusForbidden)
	case c == nil:
		w.WriteHeader(http.StatusNotFound)
	case now.redirect != "":
		http.Redirect(w, r, now.redirect, http.StatusFound)
	case now.failures > 0:
		w.WriteHeader(http.StatusServiceUnavailable)
	default:
		if now.hold != nil {
			select {
			case <-now.hold:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write(now.b)
	}
}

// Edit changes a message.
func (s *Server) Edit(channel, ts, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, m := range s.channels[channel] {
		if m.TS == ts {
			s.channels[channel][i].Text = text
		}
	}
}

// Reactions are those the bot has on a message.
func (s *Server) Reactions(channel, ts string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reactions[channel+":"+ts])
}

// Delete removes a message.
func (s *Server) Delete(channel, ts string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channels[channel] = slices.DeleteFunc(s.channels[channel], func(m Msg) bool { return m.TS == ts })
}

// Fail makes a method fail; an empty reason ends that.
func (s *Server) Fail(method, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail[method] = reason
}

// Lose does the next call of a method and breaks the connection before the
// answer. The method "upload" is the upload of a content.
func (s *Server) Lose(method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lost[method]++
}

// Content is what the bot uploaded as a file.
func (s *Server) Content(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.contents[id]; c != nil {
		return string(c.b)
	}
	return ""
}

// Limit makes the next call of a method answer 429.
func (s *Server) Limit(method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limit[method]++
}

// Slow makes every call of a method take that long; 0 ends that.
func (s *Server) Slow(method string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.slow[method] = d
}

// HoldCalls makes the calls of a method wait until release is called.
func (s *Server) HoldCalls(method string) (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := make(chan struct{})
	s.held[method] = c
	return sync.OnceFunc(func() { close(c) })
}

// Posts returns what the bot sent.
func (s *Server) Posts() []Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Post{}, s.posts...)
}

// Calls counts the calls of a method.
func (s *Server) Calls(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[method]
}

// Connected reports whether the bot is.
func (s *Server) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil
}

// Drop ends the connection, as Slack does every few hours.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}

// Event sends an event of the Events API and returns whether it was
// acknowledged; it is not when the bot is not connected.
func (s *Server) Event(event map[string]any) bool {
	return s.push("events_api", map[string]any{"type": "event_callback", "team_id": Team, "api_app_id": "A1", "event_id": "Ev1", "event_time": 1, "event": event})
}

// Mention says something to the bot in a channel and sends the event.
func (s *Server) Mention(channel string, m Msg) bool {
	s.Say(channel, m)
	return s.Event(map[string]any{"type": "app_mention", "user": m.User, "text": m.Text, "ts": m.TS, "thread_ts": m.Thread, "channel": channel, "event_ts": m.TS, "bot_id": m.BotID, "files": m.Files})
}

// Message sends the event of an ordinary message.
func (s *Server) Message(channel, kind string, m Msg) bool {
	s.Say(channel, m)
	return s.Event(map[string]any{"type": "message", "user": m.User, "text": m.Text, "ts": m.TS, "thread_ts": m.Thread, "channel": channel, "channel_type": kind, "event_ts": m.TS, "bot_id": m.BotID, "subtype": m.Sub, "files": m.Files})
}

// React sends the event of a reaction to a message. name is Slack's name of
// the emoji.
func (s *Server) React(channel, ts, user, name string) bool {
	return s.Event(map[string]any{"type": "reaction_added", "user": user, "reaction": name, "item": map[string]any{"type": "message", "channel": channel, "ts": ts}, "event_ts": ts})
}

// Robot adds a user that is a bot.
func (s *Server) Robot(id, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.names[id], s.robots[id] = name, true
}

// Slash sends the slash command.
func (s *Server) Slash(channel, user, text string) bool {
	s.mu.Lock()
	s.n++
	id := s.n
	s.mu.Unlock()
	return s.push("slash_commands", map[string]any{"command": "/spacemate", "text": text, "channel_id": channel, "channel_name": "general", "user_id": user, "team_id": Team, "trigger_id": fmt.Sprint("t", id)})
}

// Shortcut sends the message shortcut.
func (s *Server) Shortcut(channel, user string, m Msg) bool {
	return s.push("interactive", map[string]any{"type": "message_action", "callback_id": "create_task", "trigger_id": "s" + m.TS, "team": map[string]any{"id": Team},
		"channel": map[string]any{"id": channel, "name": "general"}, "user": map[string]any{"id": user, "team_id": Team}, "message": map[string]any{"type": "message", "user": m.User, "text": m.Text, "ts": m.TS, "thread_ts": m.Thread, "files": m.Files}})
}

func (s *Server) push(kind string, payload any) bool {
	s.mu.Lock()
	s.n++
	id, ack := fmt.Sprint("env", s.n), make(chan bool, 1)
	s.acks[id] = ack
	if s.conn == nil {
		s.mu.Unlock()
		return false
	}
	err := s.conn.WriteJSON(map[string]any{"type": kind, "envelope_id": id, "accepts_response_payload": false, "payload": payload})
	s.mu.Unlock()
	if err != nil {
		return false
	}
	select {
	case <-ack:
		return true
	case <-time.After(3 * time.Second): // as long as Slack waits
		return false
	}
}

func isChannel(id string) bool {
	return strings.HasPrefix(id, "C") || strings.HasPrefix(id, "D") || strings.HasPrefix(id, "G")
}

func (s *Server) socket(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	c, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.conn = c
	_ = c.WriteJSON(map[string]any{"type": "hello", "num_connections": 1})
	s.mu.Unlock()
	for {
		var in struct {
			EnvelopeID string `json:"envelope_id"`
		}
		if c.ReadJSON(&in) != nil {
			s.mu.Lock()
			if s.conn == c {
				s.conn = nil
			}
			s.mu.Unlock()
			return
		}
		s.mu.Lock()
		if a := s.acks[in.EnvelopeID]; a != nil {
			a <- true
			delete(s.acks, in.EnvelopeID)
		}
		s.mu.Unlock()
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/socket" {
		s.socket(w, r)
		return
	}
	if id, ok := strings.CutPrefix(r.URL.Path, "/files/"); ok {
		s.file(w, r, id)
		return
	}
	method := strings.TrimPrefix(r.URL.Path, "/api/")
	uploaded, isUpload := strings.CutPrefix(r.URL.Path, "/upload/")
	if isUpload {
		method = "upload"
	} else {
		_ = r.ParseForm()
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		token = r.Form.Get("token")
	}
	s.mu.Lock()
	slow, held := s.slow[method], s.held[method]
	s.mu.Unlock()
	if held != nil {
		select {
		case <-held:
		case <-r.Context().Done():
			return
		}
	}
	if slow > 0 {
		select {
		case <-time.After(slow):
		case <-r.Context().Done():
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[method]++
	answer := func(v map[string]any) {
		if s.lost[method] > 0 {
			s.lost[method]--
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	refuse := func(why string) { answer(map[string]any{"ok": false, "error": why}) }
	want := BotToken
	if method == "apps.connections.open" {
		want = AppToken
	}
	if token != want {
		refuse("invalid_auth")
		return
	}
	if s.limit[method] > 0 {
		s.limit[method]--
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	if why := s.fail[method]; why != "" {
		refuse(why)
		return
	}
	f := r.Form
	switch method {
	case "upload":
		in, _, err := r.FormFile("filename")
		if err != nil {
			in, _, err = r.FormFile("file")
		}
		x := s.uploads[uploaded]
		if err != nil || x == nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(in)
		if len(b) != x.Size {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.contents[uploaded] = &content{b: b}
		answer(map[string]any{"ok": true})
	case "files.getUploadURLExternal":
		n, _ := strconv.Atoi(f.Get("length"))
		if n < 1 {
			refuse("missing_argument")
			return
		}
		s.n++
		id := fmt.Sprint("FUP", s.n)
		s.uploads[id] = &File{ID: id, Name: f.Get("filename"), Size: n, URL: s.srv.URL + "/files/" + id}
		answer(map[string]any{"ok": true, "upload_url": s.srv.URL + "/upload/" + id, "file_id": id})
	case "files.completeUploadExternal":
		// As documented: channel_id is a channel ID, channels are channel or
		// user IDs, and a reply goes to one channel.
		channel, many := f.Get("channel_id"), f.Get("channels")
		if channel != "" && !isChannel(channel) || many != "" && (strings.Contains(many, ",") && f.Get("thread_ts") != "" || slices.ContainsFunc(strings.Split(many, ","), func(c string) bool {
			return !isChannel(c) && !strings.HasPrefix(c, "U") && !strings.HasPrefix(c, "W")
		})) {
			refuse("channel_not_found")
			return
		}
		if channel == "" {
			channel, _, _ = strings.Cut(many, ",") // the bot sends one
			if !isChannel(channel) {
				channel = "D" + channel[min(1, len(channel)):]
			}
		}
		var list []struct{ ID, Title string }
		_ = json.Unmarshal([]byte(f.Get("files")), &list)
		shown := []File{}
		for _, x := range list {
			if s.uploads[x.ID] == nil || s.contents[x.ID] == nil {
				refuse("file_not_found")
				return
			}
			shown = append(shown, *s.uploads[x.ID])
		}
		for _, x := range shown {
			delete(s.uploads, x.ID) // it "can only be called once"
		}
		s.n++
		ts := fmt.Sprintf("%d.%06d", time.Now().Unix(), s.n)
		s.posts = append(s.posts, Post{Method: method, Channel: channel, Text: f.Get("initial_comment"), Thread: f.Get("thread_ts"), TS: ts, Files: shown})
		s.channels[channel] = append(s.channels[channel], Msg{User: Bot, BotID: "BBOT", TS: ts, Thread: f.Get("thread_ts"), Files: shown})
		answer(map[string]any{"ok": true, "files": list})
	case "auth.test":
		w.Header().Set("X-OAuth-Scopes", s.Scopes)
		answer(map[string]any{"ok": true, "url": "https://example.slack.com/", "team": "Example", "user": "spacemate", "team_id": Team, "user_id": Bot, "bot_id": "BBOT"})
	case "apps.connections.open":
		answer(map[string]any{"ok": true, "url": strings.Replace(s.srv.URL, "http", "ws", 1) + "/socket"})
	case "users.info":
		id := f.Get("user")
		name, ok := s.names[id]
		if !ok {
			refuse("user_not_found")
			return
		}
		team := Team
		if s.foreign[id] {
			team = "T9999"
		}
		answer(map[string]any{"ok": true, "user": map[string]any{"id": id, "team_id": team, "name": name, "real_name": name, "profile": map[string]any{"display_name": name, "email": s.emails[id].address}, "is_email_confirmed": s.emails[id].confirmed, "is_stranger": s.foreign[id], "is_bot": s.robots[id]}})
	case "conversations.info":
		answer(map[string]any{"ok": true, "channel": map[string]any{"id": f.Get("channel"), "name": "orbit-dev"}})
	case "conversations.replies", "conversations.history":
		list := []Msg{}
		for _, m := range s.channels[f.Get("channel")] {
			in := method == "conversations.history" && m.Thread == "" || method == "conversations.replies" && (m.TS == f.Get("ts") || m.Thread == f.Get("ts"))
			// Slack also gives the first message of a thread when it is older.
			if in && (f.Get("latest") == "" || m.TS <= f.Get("latest")) && (m.TS >= f.Get("oldest") || method == "conversations.replies" && m.TS == f.Get("ts")) {
				list = append(list, m)
			}
		}
		from, _ := strconv.Atoi(f.Get("cursor"))
		to := min(from+s.PageSize, len(list))
		next := ""
		if to < len(list) {
			next = strconv.Itoa(to)
		}
		answer(map[string]any{"ok": true, "messages": list[from:to], "has_more": next != "", "response_metadata": map[string]any{"next_cursor": next}})
	case "chat.postMessage", "chat.postEphemeral":
		s.n++
		ts := fmt.Sprintf("%d.%06d", time.Now().Unix(), s.n)
		s.posts = append(s.posts, Post{Method: method, Channel: f.Get("channel"), User: f.Get("user"), Text: f.Get("text"), Thread: f.Get("thread_ts"), Broadcast: f.Get("reply_broadcast"), TS: ts})
		if method == "chat.postMessage" {
			s.channels[f.Get("channel")] = append(s.channels[f.Get("channel")], Msg{User: Bot, BotID: "BBOT", Text: f.Get("text"), TS: ts, Thread: f.Get("thread_ts")})
		}
		channel := f.Get("channel")
		if person, ok := strings.CutPrefix(channel, "U"); ok {
			channel = "D" + person
		}
		answer(map[string]any{"ok": true, "channel": channel, "ts": ts, "message_ts": ts})
	case "files.info":
		id := f.Get("file")
		c := s.contents[id]
		if c == nil {
			refuse("file_not_found")
			return
		}
		answer(map[string]any{"ok": true, "file": File{ID: id, Size: len(c.b), URL: s.srv.URL + "/files/" + id}})
	case "reactions.add", "reactions.remove":
		at, name := f.Get("channel")+":"+f.Get("timestamp"), f.Get("name")
		has := slices.Contains(s.reactions[at], name)
		switch {
		case method == "reactions.add" && has:
			refuse("already_reacted")
			return
		case method == "reactions.add":
			s.reactions[at] = append(s.reactions[at], name)
		case !has:
			refuse("no_reaction")
			return
		default:
			s.reactions[at] = slices.DeleteFunc(s.reactions[at], func(n string) bool { return n == name })
		}
		answer(map[string]any{"ok": true})
	default:
		refuse("unknown_method")
	}
}
