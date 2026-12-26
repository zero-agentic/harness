package agent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/providers"
)

func TestKeyIsReadOncePerRun(t *testing.T) {
	var keys atomic.Int32
	s := newScript(call(cl("1", "a")), say("x"), say("y"))
	a := newAgent(s, Config{Tools: []AgentTool{tool("a", nil)}, Key: func(context.Context) (string, error) {
		return "key" + string(rune('0'+keys.Add(1))), nil
	}})
	a.Run(context.Background(), task("t"))
	a.Run(context.Background(), Message{Kind: kindResume, Message: ai.UserText("again")})
	if keys.Load() != 2 {
		t.Errorf("Key called %d times", keys.Load())
	}
	reqs := s.requests()
	if reqs[0].APIKey != "key1" || reqs[1].APIKey != "key1" || reqs[2].APIKey != "key2" {
		t.Errorf("keys = %q %q %q", reqs[0].APIKey, reqs[1].APIKey, reqs[2].APIKey)
	}

	boom := errors.New("no key")
	b := newAgent(newScript(), Config{Key: func(context.Context) (string, error) { return "", boom }})
	ev := watch(b)
	if end := b.Run(context.Background(), task("t")); end.Reason != Failed || !errors.Is(end.Err, boom) {
		t.Errorf("end = %+v", end)
	}
	equal(t, "events", ev.names(), []string{"runend:failed"})
}

func TestAbortedSend(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := newScript(func(ctx context.Context, _ request) (*answered, error) {
		cancel()
		return nil, ctx.Err()
	})
	a := newAgent(s, Config{})
	if end := a.Run(ctx, task("go")); end.Reason != Aborted || !errors.Is(end.Err, context.Canceled) {
		t.Errorf("end = %+v", end)
	}
	if end := a.Run(ctx, task("again")); end.Reason != Aborted || len(s.requests()) != 1 {
		t.Errorf("a Run on a done context: %+v after %d requests", end, len(s.requests()))
	}
}

func TestAStreamWithoutItsEndFails(t *testing.T) {
	s := newScript(func(context.Context, request) (*answered, error) { return nil, nil })
	a := newAgent(s, Config{})
	if end := a.Run(context.Background(), task("go")); end.Reason != Failed || end.Err != errNoEnd {
		t.Errorf("end = %+v", end)
	}
}

func TestRefused(t *testing.T) {
	s := newScript(func(context.Context, request) (*answered, error) {
		return &answered{Message: refused(reply("", cl("1", "a")))}, nil
	})
	a := newAgent(s, Config{Tools: []AgentTool{tool("a", nil)}})
	if end := a.Run(context.Background(), task("go")); end.Reason != Refused {
		t.Errorf("end = %+v", end)
	}
	equal(t, "wire", render(a.Snapshot().Wire)[2:], []string{"tool 1: error: no_result\nNo result provided (error)"})
}

func TestPrepareRequest(t *testing.T) {
	other := ai.Model{ID: "other"}
	high := ai.ThinkingLevel("high")
	var seen []PrepareRequestContext
	s := newScript(call(cl("1", "a")), say("done"))
	a := newAgent(s, Config{System: "sys", Tools: []AgentTool{tool("a", nil)},
		PrepareRequest: func(_ context.Context, r PrepareRequestContext) (*AgentRequestUpdate, error) {
			seen = append(seen, r)
			if len(seen) > 1 {
				return nil, nil
			}
			c := r.Context
			c.SystemPrompt = "changed"
			c.Messages = append(c.Messages, ai.UserText("only once"))
			return &AgentRequestUpdate{Context: &c, Model: &other, ThinkingLevel: &high}, nil
		}})
	a.Run(context.Background(), task("go"))
	reqs := s.requests()
	if reqs[0].Model.ID != "other" || reqs[0].Thinking != high || reqs[0].SystemPrompt != "changed" || reqs[1].SystemPrompt != "changed" {
		t.Errorf("requests = %+v", reqs)
	}
	equal(t, "first", render(reqs[0].Messages), []string{"user: go", "user: only once"})
	equal(t, "second", render(reqs[1].Messages), []string{"user: go", "assistant:  <1>", "tool 1: ok a", "user: "})
	if len(seen) != 2 || len(seen[0].Context.Messages) != 1 || seen[0].Context.SystemPrompt != "sys" {
		t.Errorf("seen = %+v", seen)
	}
}

func TestPrepareRequestFails(t *testing.T) {
	s := newScript(say("never"))
	boom := errors.New("no route")
	a := newAgent(s, Config{PrepareRequest: func(context.Context, PrepareRequestContext) (*AgentRequestUpdate, error) { return nil, boom }})
	if end := a.Run(context.Background(), task("go")); end.Reason != Failed || !errors.Is(end.Err, boom) || len(s.requests()) != 0 {
		t.Errorf("end = %+v", end)
	}
}

func TestTransformContext(t *testing.T) {
	s := newScript(say("done"))
	a := newAgent(s, Config{TransformContext: func(_ context.Context, ms []ai.Message) []ai.Message {
		return append(slices.Clone(ms), ai.UserText("added"))
	}})
	a.Run(context.Background(), task("go"))
	equal(t, "request", render(s.requests()[0].Messages), []string{"user: go", "user: added"})
	if w := a.Snapshot().Wire; len(w) != 2 {
		t.Errorf("wire = %q", render(w))
	}
}

// A conversation that grows past what ClearOld keeps: the old results are
// cleared on the wire, in the log, and announced.
func TestClearedIsWrittenBackAndAnnounced(t *testing.T) {
	big := strings.Repeat("x", 40_000)
	shot := tool("shot", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		return TextResult(big, png("pixels")), nil
	})
	var steps []step
	for i := 1; i <= 8; i++ {
		steps = append(steps, call(cl(fmt.Sprint("r", i), "shot")))
	}
	steps = append(steps, say("done"))
	s := newScript(steps...)
	var a *Agent
	a = newAgent(s, Config{Model: openAI, Tools: []AgentTool{shot},
		FinishTurn: guides(&a, func(r ai.ToolResultMessage) string { return "guide of " + r.ToolCallID })})
	ev := watch(a)
	if end := a.Run(context.Background(), task("go")); end.Reason != Idle {
		t.Fatalf("end = %+v", end)
	}
	snap := a.Snapshot()
	log := map[string]Message{}
	for _, m := range snap.Messages {
		log[m.ID] = m
	}
	var announced []string
	cleared := 0
	names := ev.names()
	for i, e := range ev.events() {
		if c, ok := e.(Cleared); ok {
			if names[i+1] != "turnstart" {
				t.Errorf("Cleared is followed by %s", names[i+1])
			}
			for _, id := range c.IDs {
				if slices.Contains(announced, id) {
					t.Errorf("%s announced twice", id)
				}
				announced = append(announced, id)
			}
			cleared++
		}
	}
	if cleared == 0 {
		t.Fatal("nothing was cleared")
	}
	for i, w := range snap.Wire {
		if wm(w).Cleared() != slices.Contains(announced, snap.IDs[i]) {
			t.Errorf("wire[%d] %s: Cleared %v, announced %v", i, snap.IDs[i], wm(w).Cleared(), announced)
		}
		if m, ok := log[snap.IDs[i]]; ok && m.Cleared() != wm(w).Cleared() {
			t.Errorf("log %s: Cleared %v, wire %v", m.ID, m.Cleared(), wm(w).Cleared())
		}
	}
	// The first result is cleared and has lost its picture's bytes, in the
	// wire and in the log; the last results are as they were.
	first, last := wm(snap.Wire[2]), wm(snap.Wire[len(snap.Wire)-3])
	if first.Message.(ai.ToolResultMessage).ToolCallID != "r1" || !first.Cleared() || len(first.Images()) != 1 || first.Images()[0].Data != nil {
		t.Errorf("first result = %+v", first)
	}
	if m := log[snap.IDs[2]]; !m.Cleared() || len(m.Images()) != 1 || m.Images()[0].Data != nil {
		t.Errorf("first result in the log = %+v", m)
	}
	if last.Cleared() || string(last.Images()[0].Data) != "pixels" {
		t.Errorf("last result = %+v", last)
	}
	if m := log[snap.IDs[len(snap.IDs)-3]]; string(m.Images()[0].Data) != "pixels" {
		t.Errorf("last result in the log = %+v", m)
	}
	// The send that carried the first guide, and the picture of the result before it, are cleared.
	if u := wm(snap.Wire[3]); !u.Cleared() || log[snap.IDs[3]].Text() != "guide of r1" || !log[snap.IDs[3]].Cleared() {
		t.Errorf("first user message = %+v", u)
	}
}

// A picture of the person's leaves the log with the message that carried
// it; that there was one stays.
func TestClearedForgetsThePersonsPictures(t *testing.T) {
	look := tool("look", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		return TextResult(strings.Repeat("x", 40_000)), nil
	})
	var a *Agent
	var said Message
	steps := []step{call(cl("r0", "look")).with(func() {
		said = a.Steer(Message{Message: ai.UserText("like this", png("pixels"))})
	})}
	for i := range 7 {
		steps = append(steps, call(cl(fmt.Sprint("r", i+1), "look")))
	}
	a = newAgent(newScript(append(steps, say("done"))...), Config{Model: openAI, Tools: []AgentTool{look}})
	a.Run(context.Background(), task("go"))
	for _, m := range a.Messages() {
		if m.ID == said.ID && (m.Text() != "like this" || len(m.Images()) != 1 || m.Images()[0].Data != nil) {
			t.Errorf("%+v", m)
		}
	}
	if said.ID == "" || said.Images()[0].Data == nil {
		t.Errorf("said %+v", said)
	}
}

func TestAFailedSendIsFollowedByOneThatAddsToTheTurn(t *testing.T) {
	apiErr := &ai.APIError{Status: 500, Message: "boom"}
	s := newScript(call(cl("1", "a")), fail(apiErr), say("ok"))
	a := newAgent(s, Config{Tools: []AgentTool{tool("a", nil)}})
	ev := watch(a)
	end := a.Run(context.Background(), task("go"))
	var got *ai.APIError
	if end.Reason != Failed || end.Err != error(apiErr) || !errors.As(end.Err, &got) {
		t.Fatalf("end = %+v", end)
	}
	if end := a.Run(context.Background(), Message{Kind: kindResume, Message: ai.UserText("again")}); end.Reason != Idle {
		t.Fatalf("end = %+v", end)
	}
	equal(t, "wire", render(s.requests()[2].Messages), []string{"user: go", "assistant:  <1>", "tool 1: ok a", "user: ", "user: again"})
	equal(t, "events", ev.names()[4:], []string{"toolstart:1", "toolend:1", "added:tool_result:1", "turnstart", "runend:failed",
		"added:resume", "turnstart", "added:assistant", "turnend", "runend:idle"})
}

func TestAFailedSendWithATurn(t *testing.T) {
	apiErr := errors.New("cut off")
	partial := func(tokens ai.Usage) step {
		return func(context.Context, request) (*answered, error) {
			return &answered{Message: withUsage(reply("partial", cl("1", "a")), tokens)}, apiErr
		}
	}
	t.Run("with tokens", func(t *testing.T) {
		s := newScript(partial(ai.Usage{Input: 5}))
		a := newAgent(s, Config{Tools: []AgentTool{tool("a", nil)}})
		ev := watch(a)
		end := a.Run(context.Background(), task("go"))
		if end.Reason != Failed || end.Err != apiErr {
			t.Fatalf("end = %+v", end)
		}
		var te TurnEnd
		for _, e := range ev.events() {
			if x, ok := e.(TurnEnd); ok {
				te = x
			}
		}
		if te.Err != apiErr || te.Message.Text() != "partial" {
			t.Errorf("TurnEnd = %+v", te)
		}
		// The turn the request cut off is not in the conversation, nor are its calls.
		equal(t, "wire", render(a.Snapshot().Wire), []string{"user: go"})
	})
	t.Run("without tokens", func(t *testing.T) {
		s := newScript(partial(ai.Usage{}))
		a := newAgent(s, Config{Tools: []AgentTool{tool("a", nil)}})
		ev := watch(a)
		a.Run(context.Background(), task("go"))
		equal(t, "events", ev.names(), []string{"added:task", "turnstart", "runend:failed"})
	})
}

// A model set from another goroutine while a request is in flight takes
// effect at the next request, with its key, for the later Runs too; each
// turn's usage comes with the model it went to.
func TestSetModelTakesEffectAtTheNextRequest(t *testing.T) {
	opus := ai.Model{Provider: providers.Anthropic, API: ai.APIAnthropicMessages, ID: "claude-opus-5-5"}
	kimi := ai.Model{Provider: providers.CustomOpenAI, API: ai.APIOpenAICompletions, ID: "kimi-k2"}
	var keys atomic.Int32
	var a *Agent
	set := func() {
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.SetModel(kimi, "key-kimi")
		}()
		wg.Wait()
	}
	s := newScript(call(cl("1", "a")).with(set).tokens(10), say("x").tokens(20), say("y"))
	a = newAgent(s, Config{Model: opus, Tools: []AgentTool{tool("a", nil)}, Key: func(context.Context) (string, error) {
		keys.Add(1)
		return "key-opus", nil
	}})
	var turns []ai.Model
	a.Subscribe(func(e Event) {
		if te, ok := e.(TurnEnd); ok {
			turns = append(turns, te.Model)
		}
	})
	a.Run(context.Background(), task("t"))
	a.Run(context.Background(), Message{Kind: kindResume, Message: ai.UserText("again")})
	reqs := s.requests()
	got := func(i int) string { return reqs[i].Model.ID + " " + reqs[i].APIKey }
	equal(t, "requests", []string{got(0), got(1), got(2)},
		[]string{"claude-opus-5-5 key-opus", "kimi-k2 key-kimi", "kimi-k2 key-kimi"})
	if keys.Load() != 1 {
		t.Errorf("Key called %d times", keys.Load())
	}
	if !reflect.DeepEqual(turns, []ai.Model{opus, kimi, kimi}) {
		t.Errorf("turns priced with %v", turns)
	}
	if !reflect.DeepEqual(a.Model(), kimi) {
		t.Errorf("Model = %v", a.Model())
	}
}

// A dropped key, SetModel's too, is asked for again at the next Run.
func TestDropKey(t *testing.T) {
	opus := ai.Model{Provider: providers.Anthropic, API: ai.APIAnthropicMessages, ID: "claude-opus-5-5"}
	var keys atomic.Int32
	s := newScript(say("x"), say("y"))
	a := newAgent(s, Config{Model: opus, Key: func(context.Context) (string, error) {
		return fmt.Sprintf("key-%d", keys.Add(1)), nil
	}})
	a.Run(context.Background(), task("t"))
	a.SetModel(opus, "key-set")
	a.DropKey()
	a.Run(context.Background(), Message{Kind: kindResume, Message: ai.UserText("again")})
	reqs := s.requests()
	equal(t, "keys", []string{reqs[0].APIKey, reqs[1].APIKey}, []string{"key-1", "key-2"})
}
