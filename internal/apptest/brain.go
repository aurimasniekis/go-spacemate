package apptest

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
)

// Brain stands in for Claude: a test says what it answers and which tools it
// calls, which are the real ones.
type Brain struct {
	mu    sync.Mutex
	think func(*Turn) string
	turns []*Turn
	err   error
}

// Turn is one request to a Brain.
type Turn struct {
	System, Prompt string
	Tools          []string
	Images         []chat.Image
	ctx            context.Context //nolint:containedctx // of the one request this is
	client         *mcp.ClientSession
}

// Think sets what the brain does from now on.
func (b *Brain) Think(f func(*Turn) string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.think, b.err = f, nil
}

// Fail makes every request fail.
func (b *Brain) Fail(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.err = err
}

// Turns returns the requests so far.
func (b *Brain) Turns() []*Turn {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]*Turn{}, b.turns...)
}

// Last returns the newest request.
func (b *Brain) Last() *Turn {
	list := b.Turns()
	if len(list) == 0 {
		return &Turn{}
	}
	return list[len(list)-1]
}

// Ask implements chat.Runtime.
func (b *Brain) Ask(ctx context.Context, _ settings.AssistantValues, job chat.Job) (chat.Answer, error) {
	t := &Turn{System: job.System, Prompt: job.Prompt, Images: job.Images, ctx: ctx}
	if job.Tools != nil {
		server, client := mcp.NewInMemoryTransports()
		ss, err := job.Tools.Connect(ctx, server, nil)
		if err != nil {
			return chat.Answer{}, err
		}
		defer func() { _ = ss.Close() }()
		if t.client, err = mcp.NewClient(&mcp.Implementation{Name: "brain", Version: "1"}, nil).Connect(ctx, client, nil); err != nil {
			return chat.Answer{}, err
		}
		defer func() { _ = t.client.Close() }()
		list, err := t.client.ListTools(ctx, nil)
		if err != nil {
			return chat.Answer{}, err
		}
		for _, x := range list.Tools {
			t.Tools = append(t.Tools, x.Name)
		}
	}
	b.mu.Lock()
	b.turns = append(b.turns, t)
	think, err := b.think, b.err
	b.mu.Unlock()
	if err != nil {
		return chat.Answer{}, err
	}
	text := "I do not know."
	if think != nil {
		text = think(t)
	}
	if ctx.Err() != nil {
		return chat.Answer{}, ctx.Err()
	}
	if job.OnText != nil {
		job.OnText(text)
	}
	return chat.Answer{Text: text, Model: "test", Turns: 1, InputTokens: 10, OutputTokens: 5, CostUSD: 0.01}, nil
}

// Call calls a tool and returns its answer, or "error: " and why not.
func (t *Turn) Call(name string, args map[string]any) string {
	if args == nil {
		args = map[string]any{}
	}
	res, err := t.client.CallTool(t.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "error: " + err.Error()
	}
	var b strings.Builder
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	if res.IsError {
		return "error: " + b.String()
	}
	return b.String()
}

// Propose proposes a task and returns its key.
func (t *Turn) Propose(title, description string) string {
	var out struct {
		Task struct{ Key string }
	}
	text := t.Call("create_task_proposal", map[string]any{"title": title, "description": description, "type": "feature"})
	if json.Unmarshal([]byte(text), &out) != nil {
		return text
	}
	return out.Task.Key
}

// Done waits for the context of the request to end.
func (t *Turn) Done() <-chan struct{} { return t.ctx.Done() }
