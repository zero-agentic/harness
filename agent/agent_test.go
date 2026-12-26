package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/zero-agentic/harness/ai"
)

func TestSubscribersRunOnTheLoopGoroutine(t *testing.T) {
	var loop uint64
	var mu sync.Mutex
	var elsewhere []string
	note := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		if goroutineID() != loop {
			elsewhere = append(elsewhere, what)
		}
	}
	ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) { return TextResult("r"), nil })
	s := newScript(call(cl("1", "a"), cl("2", "a")).with(func() { note("send") }), say("done").with(func() { note("send") }))
	a := newAgent(s, Config{
		Tools: []AgentTool{ta},
		Key:   func(context.Context) (string, error) { note("key"); return "k", nil },
		Compose: func(ps []Message) ai.UserMessage {
			note("compose")
			return join(ps)
		},

		BeforeToolCall: func(context.Context, BeforeToolCallContext) (*BeforeToolCallResult, error) {
			note("before call")
			return nil, nil
		},
		AfterToolCall: func(context.Context, AfterToolCallContext) (*AfterToolCallResult, error) {
			note("after call")
			return nil, nil
		},
		FinishTurn: func(context.Context, AgentTurnContext) *AgentTurnDecision { note("finish"); return nil },
		PrepareRequest: func(context.Context, PrepareRequestContext) (*AgentRequestUpdate, error) {
			note("request")
			return nil, nil
		},
		PrepareNextTurn: func(context.Context, AgentTurnContext) (*AgentLoopTurnUpdate, error) {
			note("next turn")
			return nil, nil
		},
		TransformContext: func(_ context.Context, ms []ai.Message) []ai.Message { note("transform"); return ms },
	})
	var order []string
	all := watch(a)
	a.Subscribe(func(e Event) { note("first subscriber"); order = append(order, "1") })
	var cancel func()
	cancel = a.Subscribe(func(e Event) {
		note("second subscriber")
		order = append(order, "2")
		if _, ok := e.(TurnEnd); ok {
			cancel()
			cancel() // more than once
		}
	})
	done := make(chan End)
	go func() { loop = goroutineID(); done <- a.Run(context.Background(), task("go")) }()
	within(t, "Run", func() { <-done })
	if len(elsewhere) != 0 {
		t.Errorf("not on the loop goroutine: %q", elsewhere)
	}
	for _, g := range all.gids {
		if g != loop {
			t.Errorf("an event was delivered on goroutine %d, not %d", g, loop)
			break
		}
	}
	// Both see each event, in the order they subscribed, until the second
	// cancels at the first TurnEnd (the sixth event, after the answer's
	// start and end).
	n := len(all.all)
	want := strings.Repeat("12", 6) + strings.Repeat("1", n-6)
	if got := strings.Join(order, ""); got != want {
		t.Errorf("order = %s, want %s", got, want)
	}
}
