package claude_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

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
