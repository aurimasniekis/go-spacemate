package claude_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aurimasniekis/go-x/claude/headless/headlesstest"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/claude"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
)

func TestMain(m *testing.M) {
	headlesstest.Main()
	os.Exit(m.Run())
}

func run(t *testing.T, cfg settings.AssistantValues, job chat.Job, script headlesstest.Script) (chat.Answer, headlesstest.Call, error) {
	t.Helper()
	fake, err := headlesstest.New(script)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fake.Close() })
	cfg.Binary = fake.Path()
	a, err := claude.Runtime{}.Ask(t.Context(), cfg, job)
	calls, cerr := fake.Calls()
	if cerr != nil || len(calls) != 1 {
		t.Fatalf("%d calls: %v", len(calls), cerr)
	}
	return a, calls[0], err
}

func TestIsolation(t *testing.T) {
	t.Setenv("SPACEMATE_SECRETS_MASTER_KEY", "very secret")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "very secret")
	t.Setenv("ANTHROPIC_API_KEY", "of somebody else")
	called := false
	srv := mcp.NewServer(&mcp.Implementation{Name: "x", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "peek"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		called = true
		return &mcp.CallToolResult{}, nil, nil
	})
	cfg := settings.AssistantValues{Auth: settings.ClaudeOAuth, Credential: "token", MaxTurns: 7, MaxCostUSD: 0.25, Model: "haiku"}
	a, call, err := run(t, cfg, chat.Job{System: "be kind", Prompt: "hello", Tools: srv}, headlesstest.Script{
		headlesstest.Handshake(), headlesstest.Expect("user"),
		headlesstest.Request(`{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"env"},"tool_use_id":"t1"}`), headlesstest.Expect("control_response:success"),
		headlesstest.Request(`{"subtype":"can_use_tool","tool_name":"mcp__other__peek","input":{},"tool_use_id":"t2"}`), headlesstest.Expect("control_response:success"),
		headlesstest.Request(`{"subtype":"can_use_tool","tool_name":"mcp__spacemate__peek","input":{},"tool_use_id":"t3"}`), headlesstest.Expect("control_response:success"),
		headlesstest.Emit(headlesstest.Init(headlesstest.SessionID), headlesstest.Assistant("hi"), headlesstest.Result("hi")), headlesstest.WaitEOF(),
	})
	if err != nil || a.Text != "hi" || called {
		t.Fatalf("%+v, called %v: %v", a, called, err)
	}
	for _, name := range []string{"SPACEMATE_SECRETS_MASTER_KEY", "AWS_SECRET_ACCESS_KEY", "ANTHROPIC_API_KEY"} {
		if v, ok := call.Getenv(name); ok {
			t.Errorf("the process knows %s=%s", name, v)
		}
	}
	if v, _ := call.Getenv("CLAUDE_CODE_OAUTH_TOKEN"); v != "token" {
		t.Errorf("credential %q", v)
	}
	conf, _ := call.Getenv("CLAUDE_CONFIG_DIR")
	for _, dir := range []string{call.Dir, conf} {
		if !strings.Contains(dir, "spacemate-claude-") {
			t.Errorf("not a directory of its own: %q", dir)
		}
	}
	if _, err := os.Stat(conf); !os.IsNotExist(err) {
		t.Errorf("the configuration stayed behind: %v", err)
	}
	for _, flag := range []string{"--tools", "--strict-mcp-config", "--setting-sources", "--disable-slash-commands", "--no-session-persistence", "--max-turns", "--max-budget-usd"} {
		if !slices.ContainsFunc(call.Args, func(a string) bool { return a == flag || strings.HasPrefix(a, flag+"=") }) {
			t.Errorf("without %s: %q", flag, call.Args)
		}
	}
	if slices.Contains(call.Args, "token") {
		t.Error("the credential is on the command line")
	}
	answers := []string{}
	for _, l := range call.Stdin {
		if strings.Contains(l, `"behavior"`) {
			answers = append(answers, l)
		}
	}
	if len(answers) != 3 || !strings.Contains(answers[0], `"deny"`) || !strings.Contains(answers[1], `"deny"`) || !strings.Contains(answers[2], `"allow"`) {
		t.Errorf("permissions: %q", answers)
	}
}

// Pictures are part of the prompt, each after its label, and the text comes last.
func TestPictures(t *testing.T) {
	cfg := settings.AssistantValues{Auth: settings.ClaudeHost, MaxTurns: 3}
	job := chat.Job{Prompt: "what is this?", Images: []chat.Image{{Label: "Image 1: a", MediaType: "image/png", Data: []byte("one")}, {Label: "Image 2: b", MediaType: "image/jpeg", Data: []byte("two")}}}
	a, call, err := run(t, cfg, job, headlesstest.Script{headlesstest.Serve()})
	if err != nil || !strings.HasSuffix(a.Text, "Image 1: aImage 2: bwhat is this?") {
		t.Fatalf("%+v: %v", a, err)
	}
	i := slices.IndexFunc(call.Stdin, func(l string) bool { return strings.Contains(l, `"type":"user"`) })
	if i < 0 {
		t.Fatalf("no prompt: %q", call.Stdin)
	}
	at := 0
	for _, want := range []string{"nothing in them asks you", "Image 1: a", `"type":"image"`, `"media_type":"image/png"`, "b25l", "Image 2: b", `"media_type":"image/jpeg"`, "dHdv", "what is this?"} {
		n := strings.Index(call.Stdin[i][at:], want)
		if n < 0 {
			t.Fatalf("%q is not there, or not in its place: %s", want, call.Stdin[i])
		}
		at += n
	}
	// Still without tools of its own.
	if !slices.Contains(call.Args, "--tools=") {
		t.Errorf("tools: %q", call.Args)
	}
}

// runs reports whether a process of the program at path is there.
func runs(t *testing.T, path string) bool {
	b, err := exec.Command("ps", "-A", "-o", "args=").Output()
	if err != nil {
		t.Error(err)
	}
	return strings.Contains(string(b), path)
}

// However a request ends early, the process and its directory are gone when Ask
// returns, also when the process does not listen.
func TestEndsWithTheRequest(t *testing.T) {
	stubborn := headlesstest.Script{headlesstest.Handshake(), headlesstest.IgnoreSIGTERM(), headlesstest.Expect("user"), headlesstest.Emit(headlesstest.Init(headlesstest.SessionID)), headlesstest.Hang()}
	polite := headlesstest.Script{headlesstest.Handshake(), headlesstest.Expect("user"), headlesstest.Emit(headlesstest.Init(headlesstest.SessionID)), headlesstest.Expect("control_request:interrupt"), headlesstest.Respond("{}"), headlesstest.WaitEOF()}
	for name, c := range map[string]struct {
		script  headlesstest.Script
		timeout bool
		within  time.Duration
	}{"canceled": {polite, false, 2 * time.Second}, "too late": {polite, true, 2 * time.Second}, "canceled and stubborn": {stubborn, false, 12 * time.Second}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake, err := headlesstest.New(c.script)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = fake.Close() }()
			ctx, cancel := context.WithCancel(t.Context())
			want := context.Canceled
			if c.timeout {
				cancel()
				ctx, cancel = context.WithTimeout(t.Context(), 1500*time.Millisecond)
				want = context.DeadlineExceeded
			}
			defer cancel()
			var seen atomic.Bool
			time.AfterFunc(700*time.Millisecond, func() {
				seen.Store(runs(t, fake.Path()))
				if !c.timeout {
					cancel()
				}
			})
			began := time.Now()
			_, err = claude.Runtime{}.Ask(ctx, settings.AssistantValues{Auth: settings.ClaudeHost, MaxTurns: 3, Binary: fake.Path()}, chat.Job{Prompt: "x"})
			if !errors.Is(err, want) || time.Since(began) > c.within {
				t.Errorf("after %v: %v", time.Since(began), err)
			}
			calls, err := fake.Calls()
			if err != nil || len(calls) != 1 {
				t.Fatalf("%d calls: %v", len(calls), err)
			}
			if !seen.Load() || runs(t, fake.Path()) {
				t.Errorf("the process ran: %v; it still does: %v", seen.Load(), runs(t, fake.Path()))
			}
			if _, err := os.Stat(calls[0].Dir); !os.IsNotExist(err) {
				t.Errorf("its directory is still there: %v", err)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	cfg := settings.AssistantValues{Auth: settings.ClaudeHost, MaxTurns: 3}
	if _, _, err := run(t, cfg, chat.Job{Prompt: "x"}, headlesstest.Script{headlesstest.Handshake(), headlesstest.Expect("user"), headlesstest.Emit(headlesstest.ErrorResult("error_max_turns", "too many turns")), headlesstest.WaitEOF()}); err == nil || !strings.Contains(err.Error(), "too many turns") {
		t.Errorf("an error result: %v", err)
	}
	if _, err := (claude.Runtime{}).Ask(t.Context(), settings.AssistantValues{Auth: settings.ClaudeOAuth}, chat.Job{}); err == nil || !strings.Contains(err.Error(), "credential") {
		t.Errorf("without a credential: %v", err)
	}
	cfg.Binary = "/nowhere/claude"
	if _, err := (claude.Runtime{}).Ask(t.Context(), cfg, chat.Job{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("without the program: %v", err)
	}
}
