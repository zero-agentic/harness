package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zero-agentic/harness/ai"
)

func TestParallelToolsAnswerInTheModelsOrder(t *testing.T) {
	bRan := make(chan struct{})
	// a returns only after b has: the calls must run together.
	ta := tool("a", func(ctx context.Context, _ ai.ToolCall) (AgentToolResult, error) {
		select {
		case <-bRan:
			return TextResult("A"), nil
		case <-time.After(5 * time.Second):
			r := TextResult("deadlock")
			r.IsError = true
			return r, nil
		}
	})
	tb := tool("b", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		close(bRan)
		return TextResult("B"), nil
	})
	s := newScript(call(cl("1", "a"), cl("2", "b")), say("done"))
	a := newAgent(s, Config{Tools: []AgentTool{ta, tb}})
	ev := watch(a)
	if end := a.Run(context.Background(), task("go")); end.Reason != Idle {
		t.Fatalf("end = %+v", end)
	}
	equal(t, "wire", render(s.requests()[1].Messages), []string{"user: go", "assistant:  <1> <2>", "tool 1: A", "tool 2: B", "user: "})
	equal(t, "events", ev.names(), []string{
		"added:task", "turnstart", "added:assistant", "turnend",
		"toolstart:1", "toolstart:2", "toolend:2", "toolend:1", "added:tool_result:1", "added:tool_result:2",
		"turnstart", "added:assistant", "turnend", "runend:idle"})
}

func TestASequentialToolMakesTheTurnSequential(t *testing.T) {
	var running, peak atomic.Int32
	var order []string
	var mu sync.Mutex
	run := func(name string) func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		return func(context.Context, ai.ToolCall) (AgentToolResult, error) {
			n := running.Add(1)
			if n > peak.Load() {
				peak.Store(n)
			}
			time.Sleep(20 * time.Millisecond)
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			running.Add(-1)
			return TextResult(name), nil
		}
	}
	// Only one of the tools is Sequential: all three wait for each other.
	tools := []AgentTool{tool("a", run("a")), tool("b", run("b")).sequential(), tool("c", run("c"))}
	s := newScript(call(cl("1", "a"), cl("2", "b"), cl("3", "c")), say("done"))
	a := newAgent(s, Config{Tools: tools})
	a.Run(context.Background(), task("go"))
	if peak.Load() != 1 {
		t.Errorf("%d calls ran at the same time", peak.Load())
	}
	equal(t, "order", order, []string{"a", "b", "c"})
	equal(t, "results", render(s.requests()[1].Messages)[2:5], []string{"tool 1: a", "tool 2: b", "tool 3: c"})
}

func TestBadAndUnknownCallsAreAnswered(t *testing.T) {
	s := newScript(call(
		ai.ToolCall{ID: "1", Name: "a", ArgumentsError: "args are not JSON"},
		cl("2", "nope"),
		cl("3", "a"),
	), say("done"))
	a := newAgent(s, Config{Tools: []AgentTool{tool("a", nil)}})
	ev := watch(a)
	end := a.Run(context.Background(), task("go"))
	if end.Reason != Idle {
		t.Fatalf("end = %+v", end)
	}
	equal(t, "results", render(s.requests()[1].Messages)[2:5], []string{
		"tool 1: error: invalid_argument\nInvalid arguments for tool \"a\": args are not JSON (error)",
		"tool 2: error: unknown_tool\nTool nope not found (error)",
		"tool 3: ok a"})
	equal(t, "events", ev.names()[4:], []string{"toolstart:1", "toolend:1", "toolstart:2", "toolend:2", "toolstart:3", "toolend:3",
		"added:tool_result:1", "added:tool_result:2", "added:tool_result:3", "turnstart", "added:assistant", "turnend", "runend:idle"})
}

func TestArgumentsAreValidatedAndCoerced(t *testing.T) {
	var got []map[string]any
	ta := tool("a", func(_ context.Context, c ai.ToolCall) (AgentToolResult, error) {
		got = append(got, c.Arguments)
		return TextResult("ok"), nil
	})
	ta.Parameters = map[string]any{"type": "object", "required": []any{"n"}, "properties": map[string]any{
		"n":    map[string]any{"type": "number"},
		"tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"note": map[string]any{"type": "string"},
	}}
	ta.PrepareArguments = func(args map[string]any) map[string]any {
		if v, ok := args["count"]; ok {
			args = map[string]any{"n": v}
		}
		return args
	}
	s := newScript(call(
		ai.ToolCall{ID: "1", Name: "a", Arguments: map[string]any{"n": "3", "tags": "x", "note": nil}},
		ai.ToolCall{ID: "2", Name: "a", Arguments: map[string]any{"count": 4.0}},
		ai.ToolCall{ID: "3", Name: "a", Arguments: map[string]any{"tags": []any{"x"}}},
	), say("done"))
	a := newAgent(s, Config{Tools: []AgentTool{ta.sequential()}})
	a.Run(context.Background(), task("go"))
	if len(got) != 2 || got[0]["n"] != 3.0 || !slices.Equal(got[0]["tags"].([]any), []any{"x"}) || got[1]["n"] != 4.0 {
		t.Fatalf("arguments = %v", got)
	}
	if _, ok := got[0]["note"]; ok {
		t.Errorf("a null optional field stayed: %v", got[0])
	}
	w := render(s.requests()[1].Messages)
	if !strings.HasPrefix(w[4], "tool 3: error: invalid_argument\nValidation failed for tool \"a\":\n  - ") ||
		!strings.Contains(w[4], "\n\nReceived arguments:\n{\n  \"tags\": [\n    \"x\"\n  ]\n} (error)") {
		t.Errorf("result = %q", w[4])
	}
	if c := a.Messages()[1].Message.(ai.AssistantMessage).ToolCalls()[0]; c.Arguments["n"] != "3" {
		t.Errorf("the call in the conversation changed: %v", c.Arguments)
	}
}

const abortedText = "error: aborted\nOperation aborted (error)"

func TestABatchGoesOnUnlessEveryResultTerminates(t *testing.T) {
	finish := tool("finish", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		r := TextResult("settled\nDone")
		r.Terminate, r.Details = true, "why"
		return r, nil
	}).sequential()
	s := newScript(call(cl("1", "a"), cl("2", "finish"), cl("3", "b")), say("done"))
	a := newAgent(s, Config{Tools: []AgentTool{tool("a", nil).sequential(), finish, tool("b", nil).sequential()}})
	ev := watch(a)
	if end := a.Run(context.Background(), task("go")); end.Reason != Idle || len(s.requests()) != 2 {
		t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
	}
	equal(t, "results", render(s.requests()[1].Messages)[2:5], []string{"tool 1: ok a", "tool 2: settled\nDone", "tool 3: ok b"})
	for _, e := range ev.events() {
		if te, ok := e.(ToolExecutionEnd); ok && te.Call.ID == "2" && (!te.Result.Terminate || te.Result.Details != "why") {
			t.Errorf("ToolExecutionEnd = %+v", te)
		}
	}
}

func TestABatchWhoseResultsAllTerminateEndsTheRun(t *testing.T) {
	term := func(text string) func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		return func(context.Context, ai.ToolCall) (AgentToolResult, error) {
			r := TextResult(text)
			r.Terminate = true
			return r, nil
		}
	}
	s := newScript(call(cl("1", "a"), cl("2", "b")), say("never"))
	a := newAgent(s, Config{Tools: []AgentTool{tool("a", term("A")), tool("b", term("B"))}})
	ev := watch(a)
	if end := a.Run(context.Background(), task("go")); end.Reason != Terminated || len(s.requests()) != 1 {
		t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
	}
	equal(t, "wire", render(a.Snapshot().Wire)[2:], []string{"tool 1: A", "tool 2: B"})
	names := ev.names()[4:]
	equal(t, "starts", names[:2], []string{"toolstart:1", "toolstart:2"})
	if ends := slices.Sorted(slices.Values(names[2:4])); !slices.Equal(ends, []string{"toolend:1", "toolend:2"}) {
		t.Errorf("ends = %q", names[2:4])
	}
	equal(t, "after", names[4:], []string{"added:tool_result:1", "added:tool_result:2", "runend:terminated"})

	t.Run("blocked", func(t *testing.T) {
		var ran atomic.Bool
		tb := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
			ran.Store(true)
			return TextResult("no"), nil
		})
		s := newScript(call(cl("1", "a")), say("never"))
		a := newAgent(s, Config{Tools: []AgentTool{tb}, BeforeToolCall: func(context.Context, BeforeToolCallContext) (*BeforeToolCallResult, error) {
			return &BeforeToolCallResult{Block: true, Reason: "Blocked by policy", Terminate: true}, nil
		}})
		if end := a.Run(context.Background(), task("go")); end.Reason != Terminated || len(s.requests()) != 1 || ran.Load() {
			t.Fatalf("end = %+v after %d requests, ran %v", end, len(s.requests()), ran.Load())
		}
		equal(t, "wire", render(a.Snapshot().Wire)[2:], []string{"tool 1: error: blocked\nBlocked by policy (error)"})
	})
}

func TestASteerAfterATerminatingBatchGoesOn(t *testing.T) {
	var a *Agent
	finish := tool("finish", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		a.Steer(Message{Message: ai.UserText("one more thing")})
		r := TextResult("settled")
		r.Terminate = true
		return r, nil
	})
	s := newScript(call(cl("1", "finish")), say("done"))
	a = newAgent(s, Config{Tools: []AgentTool{finish}})
	if end := a.Run(context.Background(), task("go")); end.Reason != Idle || len(s.requests()) != 2 {
		t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
	}
	equal(t, "second request", render(s.requests()[1].Messages)[2:], []string{"tool 1: settled", "user: one more thing"})
}

func TestAbortMidTool(t *testing.T) {
	t.Run("sequential", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var ran atomic.Int32
		ta := tool("a", func(ctx context.Context, _ ai.ToolCall) (AgentToolResult, error) {
			ran.Add(1)
			cancel()
			return AgentToolResult{}, errors.New("interrupted")
		}).sequential()
		s := newScript(call(cl("1", "a"), cl("2", "a"), cl("3", "a")), say("back"))
		a := newAgent(s, Config{Tools: []AgentTool{ta}})
		ev := watch(a)
		if end := a.Run(ctx, task("go")); end.Reason != Aborted || !errors.Is(end.Err, context.Canceled) || len(s.requests()) != 1 {
			t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
		}
		if ran.Load() != 1 {
			t.Errorf("ran %d times", ran.Load())
		}
		equal(t, "wire", render(a.Snapshot().Wire)[2:], []string{"tool 1: error: internal\ninterrupted (error)", "tool 2: " + abortedText, "tool 3: " + abortedText})
		equal(t, "events", ev.names()[4:], []string{"toolstart:1", "toolend:1", "added:tool_result:1", "toolstart:2", "toolend:2",
			"added:tool_result:2", "toolstart:3", "toolend:3", "added:tool_result:3", "runend:aborted"})

		// A later Run goes on from a valid conversation.
		if end := a.Run(context.Background(), Message{Kind: kindResume, Message: ai.UserText("again")}); end.Reason != Idle {
			t.Fatalf("end = %+v", end)
		}
		w := render(s.requests()[1].Messages)
		if len(w) != 6 || w[5] != "user: again" {
			t.Errorf("wire = %q", w)
		}
	})
	t.Run("parallel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		started := make(chan struct{})
		ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
			<-started
			cancel()
			return TextResult("half"), nil
		})
		tb := tool("b", func(ctx context.Context, _ ai.ToolCall) (AgentToolResult, error) {
			close(started)
			<-ctx.Done()
			return TextResult("cut"), nil
		})
		s := newScript(call(cl("1", "a"), cl("2", "b")), say("never"))
		a := newAgent(s, Config{Tools: []AgentTool{ta, tb}})
		if end := a.Run(ctx, task("go")); end.Reason != Aborted || len(s.requests()) != 1 {
			t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
		}
		equal(t, "wire", render(a.Snapshot().Wire)[2:], []string{"tool 1: half", "tool 2: cut"})
	})
	t.Run("parallel, while the calls are prepared", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var ran atomic.Int32
		ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) { ran.Add(1); return TextResult("a"), nil })
		var asked []string
		s := newScript(call(cl("1", "a"), cl("2", "a"), cl("3", "a")), say("never"))
		a := newAgent(s, Config{Tools: []AgentTool{ta}, BeforeToolCall: func(_ context.Context, c BeforeToolCallContext) (*BeforeToolCallResult, error) {
			asked = append(asked, c.ToolCall.ID)
			if c.ToolCall.ID == "2" {
				cancel()
			}
			return nil, nil
		}})
		ev := watch(a)
		if end := a.Run(ctx, task("go")); end.Reason != Aborted {
			t.Fatalf("end = %+v", end)
		}
		if ran.Load() != 0 {
			t.Errorf("ran %d times", ran.Load())
		}
		equal(t, "asked", asked, []string{"1", "2"})
		equal(t, "wire", render(a.Snapshot().Wire)[2:], []string{"tool 1: " + abortedText, "tool 2: " + abortedText, "tool 3: " + abortedText})
		var ends []string
		for _, n := range ev.names() {
			if strings.HasPrefix(n, "toolend:") {
				ends = append(ends, n)
			}
		}
		if slices.Sort(ends); !slices.Equal(ends, []string{"toolend:1", "toolend:2", "toolend:3"}) {
			t.Errorf("ends = %q", ends)
		}
	})
}

func TestToolErrorsAreResults(t *testing.T) {
	boom := tool("boom", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		return TextResult("ignored", ai.ImageContent{MimeType: "image/png"}), errors.New("it broke")
	})
	s := newScript(call(cl("1", "boom")), say("done"))
	a := newAgent(s, Config{Tools: []AgentTool{boom}})
	ev := watch(a)
	a.Run(context.Background(), task("go"))
	equal(t, "wire", render(s.requests()[1].Messages)[2:3], []string{"tool 1: error: internal\nit broke (error)"})
	for _, e := range ev.events() {
		if te, ok := e.(ToolExecutionEnd); ok && (!te.IsError || te.Result.Text() != "error: internal\nit broke") {
			t.Errorf("ToolExecutionEnd = %+v", te)
		}
	}
}

func TestAfterToolCallAndAppendedGuides(t *testing.T) {
	var a *Agent
	s := newScript(call(cl("1", "a"), cl("2", "a")), say("done"))
	a = newAgent(s, Config{
		Tools: []AgentTool{tool("a", nil)},
		AfterToolCall: func(_ context.Context, c AfterToolCallContext) (*AfterToolCallResult, error) {
			return &AfterToolCallResult{Content: TextResult(c.Result.Text() + " + " + c.ToolCall.ID).Content}, nil
		},
		FinishTurn: guides(&a, func(r ai.ToolResultMessage) string { return "guide " + r.ToolCallID }),
	})
	ev := watch(a)
	a.Run(context.Background(), task("go"))
	equal(t, "wire", render(s.requests()[1].Messages)[2:], []string{"tool 1: ok a + 1", "tool 2: ok a + 2", "user: guide 1\n\nguide 2"})
	names := ev.names()
	equal(t, "events", names[8:12], []string{"added:tool_result:1", "added:tool_result:2", "added:guide", "added:guide"})
	equal(t, "kinds", kinds(a.Messages()), []string{"task", "assistant", "tool_result", "tool_result", "guide", "guide", "assistant"})
	for _, e := range ev.events() {
		if te, ok := e.(ToolExecutionEnd); ok && te.Result.Text() != "ok a + "+te.Call.ID {
			t.Errorf("ToolExecutionEnd = %+v", te)
		}
	}
}

func TestBeforeToolCall(t *testing.T) {
	t.Run("a block and the order in a sequential turn", func(t *testing.T) {
		var order []string
		rec := func(name string) func(context.Context, ai.ToolCall) (AgentToolResult, error) {
			return func(context.Context, ai.ToolCall) (AgentToolResult, error) {
				order = append(order, "run "+name)
				return TextResult(name), nil
			}
		}
		s := newScript(call(cl("1", "a"), cl("2", "b"), cl("3", "a")), say("done"))
		a := newAgent(s, Config{Tools: []AgentTool{tool("a", rec("a")).sequential(), tool("b", rec("b"))},
			BeforeToolCall: func(_ context.Context, c BeforeToolCallContext) (*BeforeToolCallResult, error) {
				order = append(order, "before "+c.ToolCall.ID)
				if c.ToolCall.Name == "b" {
					return &BeforeToolCallResult{Block: true, Reason: "not b"}, nil
				}
				return nil, nil
			}})
		ev := watch(a)
		a.Run(context.Background(), task("go"))
		equal(t, "order", order, []string{"before 1", "run a", "before 2", "before 3", "run a"})
		equal(t, "wire", render(s.requests()[1].Messages)[2:5], []string{"tool 1: a", "tool 2: error: blocked\nnot b (error)", "tool 3: a"})
		equal(t, "events", ev.names()[4:13], []string{"toolstart:1", "toolend:1", "added:tool_result:1",
			"toolstart:2", "toolend:2", "added:tool_result:2", "toolstart:3", "toolend:3", "added:tool_result:3"})
		for _, e := range ev.events() {
			if te, ok := e.(ToolExecutionEnd); ok && te.Call.ID == "2" && (!te.IsError || te.Result.Text() != "error: blocked\nnot b") {
				t.Errorf("ToolExecutionEnd = %+v", te)
			}
		}
	})
	t.Run("an error blocks", func(t *testing.T) {
		s := newScript(call(cl("1", "a")), say("done"))
		a := newAgent(s, Config{Tools: []AgentTool{tool("a", nil)},
			BeforeToolCall: func(context.Context, BeforeToolCallContext) (*BeforeToolCallResult, error) {
				return nil, errors.New("broken")
			}})
		a.Run(context.Background(), task("go"))
		equal(t, "wire", render(s.requests()[1].Messages)[2:3], []string{"tool 1: error: blocked\nbroken (error)"})
	})
	t.Run("parallel calls are prepared first", func(t *testing.T) {
		var mu sync.Mutex
		var order []string
		note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
		rec := func(context.Context, ai.ToolCall) (AgentToolResult, error) { note("run"); return TextResult("r"), nil }
		s := newScript(call(cl("1", "a"), cl("2", "a")), say("done"))
		a := newAgent(s, Config{Tools: []AgentTool{tool("a", rec)},
			BeforeToolCall: func(_ context.Context, c BeforeToolCallContext) (*BeforeToolCallResult, error) {
				note("before " + c.ToolCall.ID)
				return nil, nil
			}})
		a.Run(context.Background(), task("go"))
		equal(t, "order", order, []string{"before 1", "before 2", "run", "run"})
	})
}

func TestAfterToolCallReplacesTheResult(t *testing.T) {
	yes := true
	ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		r := TextResult("raw")
		r.Details, r.StructuredContent = "d", map[string]any{"x": 1}
		return r, nil
	})
	var got []AgentToolResult
	s := newScript(call(cl("1", "a"), cl("2", "a")), say("done"))
	a := newAgent(s, Config{Tools: []AgentTool{ta},
		AfterToolCall: func(_ context.Context, c AfterToolCallContext) (*AfterToolCallResult, error) {
			if c.ToolCall.ID == "1" {
				return &AfterToolCallResult{Content: TextResult("changed").Content, IsError: &yes}, nil
			}
			return &AfterToolCallResult{Details: "other"}, nil
		}})
	a.Subscribe(func(e Event) {
		if te, ok := e.(ToolExecutionEnd); ok {
			got = append(got, te.Result)
		}
	})
	a.Run(context.Background(), task("go"))
	equal(t, "wire", render(s.requests()[1].Messages)[2:4], []string{"tool 1: changed (error)", "tool 2: raw"})
	slices.SortFunc(got, func(x, y AgentToolResult) int { return strings.Compare(x.Text(), y.Text()) })
	if got[0].Details != "d" || got[0].StructuredContent != nil || got[1].Details != "other" || got[1].StructuredContent == nil {
		t.Errorf("results = %+v", got)
	}
}

func TestCallsOfAnAnswerCutOffAtItsLengthDoNotRun(t *testing.T) {
	var ran atomic.Bool
	ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		ran.Store(true)
		return TextResult("r"), nil
	})
	long := func(context.Context, request) (*answered, error) {
		m := reply("", cl("1", "a"), cl("2", "a"))
		m.StopReason = ai.StopReasonLength
		return &answered{Message: m}, nil
	}
	s := newScript(long, say("done"))
	a := newAgent(s, Config{Tools: []AgentTool{ta}})
	if end := a.Run(context.Background(), task("go")); end.Reason != Idle || ran.Load() {
		t.Fatalf("end = %+v, ran %v", end, ran.Load())
	}
	want := "error: truncated\nTool call \"a\" was not executed: the response hit the output token limit, so its arguments may be truncated. " +
		"Re-issue the tool call with complete arguments. (error)"
	equal(t, "wire", render(s.requests()[1].Messages)[2:4], []string{"tool 1: " + want, "tool 2: " + want})
}

func TestToolExecutionUpdates(t *testing.T) {
	updating := AgentTool{Tool: ai.Tool{Name: "u"}, Execute: func(_ context.Context, id string, _ map[string]any, onUpdate func(AgentToolResult)) (AgentToolResult, error) {
		onUpdate(TextResult(id + " half"))
		onUpdate(TextResult(id + " most"))
		return TextResult(id + " done"), nil
	}}
	for _, mode := range []ExecutionMode{Sequential, Parallel} {
		t.Run(string(mode), func(t *testing.T) {
			s := newScript(call(cl("1", "u"), cl("2", "u")), say("done"))
			a := newAgent(s, Config{Tools: []AgentTool{updating}, ToolExecution: mode})
			ev := watch(a)
			var loop uint64
			done := make(chan End)
			go func() { loop = goroutineID(); done <- a.Run(context.Background(), task("go")) }()
			within(t, "Run", func() { <-done })
			var partials []string
			for _, e := range ev.events() {
				if u, ok := e.(ToolExecutionUpdate); ok {
					partials = append(partials, u.Partial.Text())
				}
			}
			slices.Sort(partials)
			equal(t, "partials", partials, []string{"1 half", "1 most", "2 half", "2 most"})
			for _, g := range ev.gids {
				if g != loop {
					t.Fatal("an event was delivered off the loop goroutine")
				}
			}
			if mode == Sequential {
				equal(t, "events", ev.names()[4:12], []string{"toolstart:1", "toolupdate:1", "toolupdate:1", "toolend:1", "added:tool_result:1",
					"toolstart:2", "toolupdate:2", "toolupdate:2"})
			}
		})
	}
}

func TestAbortCarriesItsCause(t *testing.T) {
	limit := errors.New("time limit")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		cancel(limit)
		return TextResult("done anyway"), nil
	}).sequential()
	var ran atomic.Int32
	tb := tool("b", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		ran.Add(1)
		return TextResult("b"), nil
	}).sequential()
	s := newScript(call(cl("1", "a"), cl("2", "b")), say("never"))
	a := newAgent(s, Config{Tools: []AgentTool{ta, tb}})
	end := a.Run(ctx, task("go"))
	if end.Reason != Aborted || !errors.Is(end.Err, limit) {
		t.Fatalf("end = %+v", end)
	}
	if ran.Load() != 0 || len(s.requests()) != 1 {
		t.Errorf("b ran %d times, %d requests", ran.Load(), len(s.requests()))
	}
	equal(t, "wire", render(a.Snapshot().Wire)[2:], []string{"tool 1: done anyway", "tool 2: " + abortedText})
}

func TestAContextDoneInBeforeToolCallRunsNoCall(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("stop")
	ran := false
	s := newScript(call(cl("1", "a")))
	a := newAgent(s, Config{
		Tools: []AgentTool{tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
			ran = true
			return TextResult("A"), nil
		})},
		BeforeToolCall: func(context.Context, BeforeToolCallContext) (*BeforeToolCallResult, error) {
			cancel(cause)
			return nil, nil
		},
	})
	end := a.Run(ctx, task("go"))
	if end.Reason != Aborted || !errors.Is(end.Err, cause) || ran {
		t.Fatalf("end = %+v, ran = %v", end, ran)
	}
	last := a.Messages()[2]
	if m := last.Message.(ai.ToolResultMessage); !m.IsError || !strings.Contains(m.Text(), "Operation aborted") {
		t.Errorf("result = %+v", m)
	}
}

func TestToolExecutionEndTellsHowLongTheToolRan(t *testing.T) {
	const took = 20 * time.Millisecond
	s := newScript(call(cl("1", "a"), cl("2", "nope")), say("done"))
	a := newAgent(s, Config{Tools: []AgentTool{tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		time.Sleep(took)
		return TextResult("A"), nil
	})}})
	durations := map[string]time.Duration{}
	a.Subscribe(func(e Event) {
		if e, ok := e.(ToolExecutionEnd); ok {
			durations[e.Call.ID] = e.Duration
		}
	})
	a.Run(context.Background(), task("go"))
	if durations["1"] < took || durations["2"] != 0 {
		t.Errorf("durations = %v", durations)
	}
}
