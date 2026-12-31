package discordbot_test

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/discordbot/discordtest"
)

// broken reports whether the server told anybody that the connection broke.
func (w *world) broken() bool {
	w.t.Helper()
	res := w.admin.Do(w.t.Context(), "GET", "/api/v1/audit-events", nil, nil)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 {
		w.t.Fatal(res.StatusCode, err)
	}
	return strings.Contains(string(b), "integration.")
}

// Discord ends connections as a matter of routine. Nothing is lost, and nobody
// hears of it.
func TestReconnect(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.brain.Think(func(*apptest.Turn) string { return "back" })
	for i, end := range []func(){func() { w.discord.Drop(0) }, w.discord.AskToReconnect, func() { w.discord.Drop(4000) }} {
		end()
		apptest.Eventually(t, "the end of the connection", func() bool { _, resumed := w.discord.Sessions(); return resumed > i || !w.discord.Connected() })
		w.discord.Tell(dev, by(sarah, at+"are you there?"))
		w.sent(i + 1)
	}
	if identified, resumed := w.discord.Sessions(); identified != 1 || resumed != 3 {
		t.Errorf("%d new sessions, %d resumed", identified, resumed)
	}
	if w.broken() || w.Discord.Status().State != "connected" {
		t.Errorf("it was reported as broken: %+v", w.Discord.Status())
	}
	// A session that is gone is replaced.
	w.discord.Forget()
	w.discord.Drop(0)
	apptest.Eventually(t, "a new session", func() bool { n, _ := w.discord.Sessions(); return n == 2 && w.discord.Connected() })
	w.discord.Tell(dev, by(sarah, at+"and now?"))
	w.sent(4)
	w.quiet(4, 4)
}

// A connection without an answer to a heartbeat is dead.
func TestSilence(t *testing.T) {
	t.Parallel()
	w := setup(t)
	// The next connection hears nothing back. The drop resumes once, the
	// silence a second time.
	w.discord.Beats(100*time.Millisecond, false)
	w.discord.Drop(0)
	apptest.Eventually(t, "a new connection", func() bool { _, resumed := w.discord.Sessions(); return resumed > 1 })
	// Beats far apart, so that a slow answer on a busy machine does not end the
	// connection that takes the request.
	w.discord.Beats(time.Minute, true)
	w.discord.Drop(0)
	w.discord.Tell(dev, by(sarah, at+"are you there?"))
	w.sent(1)
}

// A request that could not be stored comes again, and is answered once.
func TestStoreFails(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.exec(`CREATE TRIGGER full BEFORE INSERT ON invocations BEGIN SELECT RAISE(FAIL, 'the disk is full'); END`)
	w.discord.Tell(dev, by(sarah, at+"one"))
	w.discord.Tell(dev, by(max, at+"two"))
	apptest.Eventually(t, "another try", func() bool { _, resumed := w.discord.Sessions(); return resumed > 0 })
	w.quiet(0, 0)
	w.exec(`DROP TRIGGER full`)
	w.sent(2)
	w.quiet(2, 2)
	if w.broken() {
		t.Error("it was reported as broken")
	}
}

// After a short restart what came in between is answered.
func TestRestart(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.discord.Tell(dev, by(sarah, at+"before"))
	w.sent(1)
	w.discord.Tell(dev, by(sarah, "chatter")) // moves on without a request
	w.quiet(1, 1)
	w.stop()
	if n := w.count(fmt.Sprintf("chat_sessions WHERE sequence = %d", w.discord.Sequence())); n != 1 {
		t.Error("where it stopped was not stored")
	}
	w.Restart()
	w.discord.Tell(dev, by(sarah, at+"in between"))
	w.quiet(1, 1)
	w.Work()
	w.sent(2)
	w.quiet(2, 2)
	if identified, resumed := w.discord.Sessions(); identified != 1 || resumed != 1 {
		t.Errorf("%d new sessions, %d resumed", identified, resumed)
	}
}

// Discord resets the token of a bot that signs in too often.
func TestTooManyStarts(t *testing.T) {
	t.Parallel()
	w := setup(t)
	w.discord.Starts(50, 3*time.Second)
	w.discord.Forget()
	w.discord.Drop(4009)
	apptest.Eventually(t, "the reason", func() bool { return strings.Contains(w.Discord.Status().Error, "too many new connections") })
	if n, _ := w.discord.Sessions(); n != 1 {
		t.Errorf("%d new sessions", n)
	}
	w.discord.Starts(1000, time.Hour)
	w.connected() // when the time has come
}

func TestWrongToken(t *testing.T) {
	t.Parallel()
	w := setup(t)
	set := func(token string, status int) {
		t.Helper()
		w.admin.Put(status, "/api/v1/settings/discord", map[string]any{"enabled": true, "token": token}, nil)
	}
	set("nonsense", 422)
	set("another-made-up-token.no-real.this-is-not-a-real-discord-token", 200)
	why := func() {
		t.Helper()
		apptest.Eventually(t, "the reason", func() bool { return strings.Contains(w.Discord.Status().Error, "token is not valid") })
	}
	why()
	n := w.discord.Calls("GET /applications/@me")
	time.Sleep(1500 * time.Millisecond) // a connection that failed otherwise is tried again after a second
	if again := w.discord.Calls("GET /applications/@me"); again != n || !w.broken() {
		t.Errorf("tried %d times more", again-n)
	}
	set(discordtest.Token, 200)
	w.connected()
	// The gateway can refuse it too, when it is replaced in Discord.
	w.discord.Refuse()
	w.discord.Drop(0)
	why()
	_, before := w.discord.Sessions()
	time.Sleep(1500 * time.Millisecond)
	if _, after := w.discord.Sessions(); after != before || w.Discord.Status().State != "error" {
		t.Errorf("%+v", w.Discord.Status())
	}
}
