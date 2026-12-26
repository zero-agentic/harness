package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/zero-agentic/harness/ai"
)

func TestGuidesAfterAnEndedRunGoWithTheNextRun(t *testing.T) {
	var a *Agent
	s := newScript(call(cl("1", "a")), say("done"))
	leave := guides(&a, func(ai.ToolResultMessage) string { return "about the app" })
	a = newAgent(s, Config{
		Tools: []AgentTool{tool("a", nil)},
		FinishTurn: func(ctx context.Context, t AgentTurnContext) *AgentTurnDecision {
			leave(ctx, t)
			return &AgentTurnDecision{Action: ActionEnd}
		},
	})
	if end := a.Run(context.Background(), task("go")); end.Reason != Idle || len(s.requests()) != 1 {
		t.Fatalf("end = %+v", end)
	}
	a.Run(context.Background(), Message{Kind: kindResume, Message: ai.UserText("continue")})
	w := render(s.requests()[1].Messages)
	equal(t, "wire", w[2:], []string{"tool 1: ok a", "user: continue\n\nabout the app"})
	// Once: a third Run does not carry it again.
	s.steps = []step{say("again")}
	a.Run(context.Background(), Message{Kind: kindResume, Message: ai.UserText("more")})
	equal(t, "third", render(s.requests()[2].Messages)[len(w)+1:], []string{"user: more"})
}

func TestComposeOrder(t *testing.T) {
	var parts [][]string
	var ids []string
	var a *Agent
	s := newScript(call(cl("1", "a")), say("done"), say("ok"))
	a = newAgent(s, Config{
		Tools: []AgentTool{tool("a", nil)},
		FinishTurn: func(_ context.Context, t AgentTurnContext) *AgentTurnDecision {
			if len(t.ToolResults) == 0 {
				return nil
			}
			a.Append(Message{Kind: kindGuide, Message: ai.UserText("guide")}, Message{Kind: kindNote, Message: ai.UserText("note")})
			return &AgentTurnDecision{Action: ActionEnd}
		},
		Compose: func(ps []Message) ai.UserMessage {
			var ks []string
			for _, p := range ps {
				ks = append(ks, string(p.Kind)+":"+p.Text())
			}
			parts = append(parts, ks)
			if len(ps) == 0 {
				return ai.UserText("none")
			}
			return ai.UserText("composed")
		},
	})
	ev := watch(a)
	a.Run(context.Background(), task("go"))
	// Run ended after the call; the person writes, and the next Run starts.
	said := a.Steer(Message{From: "me", Message: ai.UserText("hello"), Quotes: []string{"q"}})
	if said.ID != "m6" || said.Kind != KindSaid || said.At.IsZero() {
		t.Errorf("Steer = %+v", said)
	}
	if m := a.Append(Message{Message: ai.UserText("changed")}); m[0].Kind != KindCustom || m[0].ID != "m7" {
		t.Errorf("Append = %+v", m)
	}
	a.Run(context.Background(), Message{Kind: kindResume, Message: ai.UserText("resume")})
	equal(t, "first send", parts[0], []string{"task:go"})
	equal(t, "second send", parts[1], []string{"resume:resume", "guide:guide", "note:note", "custom:changed", "said:hello"})
	for _, e := range ev.events() {
		if ts, ok := e.(TurnStart); ok {
			ids = append(ids, ts.ID)
			if len(ts.Parts) == 0 || ts.ID != ts.Parts[0] {
				t.Errorf("TurnStart = %+v", ts)
			}
		}
	}
	// A send with no parts still adds a message.
	s.steps = []step{say("empty")}
	a.Run(context.Background())
	equal(t, "third send", parts[2], nil)
	last := render(s.requests()[2].Messages)
	if last[len(last)-1] != "user: none" {
		t.Errorf("wire ends %q", last[len(last)-1])
	}
	if w := a.Snapshot(); len(w.IDs) != len(w.Wire) || w.IDs[len(w.IDs)-2] == "" {
		t.Errorf("ids = %q", w.IDs)
	}
}

func TestSteeringWhileAToolRunsGoesWithTheNextRequest(t *testing.T) {
	var a *Agent
	var steered Message
	ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		steered = a.Steer(Message{From: "me", Message: ai.UserText("use the other one")})
		return TextResult("result"), nil
	})
	s := newScript(call(cl("1", "a")), say("ok"))
	a = newAgent(s, Config{Tools: []AgentTool{ta}, FinishTurn: guides(&a, func(ai.ToolResultMessage) string { return "guide" })})
	ev := watch(a)
	a.Run(context.Background(), task("go"))
	// Results first, then one message: the guide, then the person's words.
	equal(t, "wire", render(s.requests()[1].Messages)[2:], []string{"tool 1: result", "user: guide\n\nuse the other one"})
	if a.HasQueuedMessages() {
		t.Errorf("queued = %+v", a.PeekQueuedMessages())
	}
	names := ev.names()
	equal(t, "events", names[len(names)-6:], []string{"added:guide", "added:said", "turnstart", "added:assistant", "turnend", "runend:idle"})
	if m := a.Messages(); m[len(m)-2].ID != steered.ID {
		t.Errorf("log = %+v, steered %+v", kinds(m), steered)
	}
}

func TestSteeringTakenBeforeTheFirstRequestComesAfterTheTask(t *testing.T) {
	s := newScript(say("ok"))
	a := newAgent(s, Config{})
	a.Steer(Message{Message: ai.UserText("also this")})
	ev := watch(a)
	a.Run(context.Background(), task("go"))
	equal(t, "wire", render(s.requests()[0].Messages), []string{"user: go\n\nalso this"})
	equal(t, "events", ev.names()[:3], []string{"added:task", "added:said", "turnstart"})
}

func TestSteeringAnswersATextTurn(t *testing.T) {
	var a *Agent
	var asked atomic.Int32
	s := newScript(say("question?").with(func() { a.Steer(Message{Message: ai.UserText("the answer")}) }), say("thanks"))
	a = newAgent(s, Config{FinishTurn: func(context.Context, AgentTurnContext) *AgentTurnDecision {
		asked.Add(1)
		return nil
	}})
	a.Run(context.Background(), task("go"))
	if asked.Load() != 2 || len(s.requests()) != 2 {
		t.Errorf("FinishTurn asked %d times, %d requests", asked.Load(), len(s.requests()))
	}
	equal(t, "second wire", render(s.requests()[1].Messages)[1:], []string{"assistant: question?", "user: the answer"})
}

func TestSteeringModes(t *testing.T) {
	steerThree := func(a **Agent) AgentTool {
		return tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
			for _, w := range []string{"one", "two", "three"} {
				(*a).Steer(Message{Message: ai.UserText(w)})
			}
			return TextResult("r"), nil
		})
	}
	t.Run("one at a time", func(t *testing.T) {
		var a *Agent
		s := newScript(call(cl("1", "a")), say("ok"), say("ok"), say("ok"))
		a = newAgent(s, Config{Tools: []AgentTool{steerThree(&a)}})
		a.Run(context.Background(), task("go"))
		if n := len(s.requests()); n != 4 {
			t.Fatalf("%d requests", n)
		}
		equal(t, "last wire", render(s.requests()[3].Messages)[2:], []string{"tool 1: r", "user: one", "assistant: ok", "user: two",
			"assistant: ok", "user: three"})
	})
	t.Run("all", func(t *testing.T) {
		var a *Agent
		s := newScript(call(cl("1", "a")), say("ok"))
		a = newAgent(s, Config{Tools: []AgentTool{steerThree(&a)}, SteeringMode: All})
		a.Run(context.Background(), task("go"))
		equal(t, "wire", render(s.requests()[1].Messages)[2:], []string{"tool 1: r", "user: one\n\ntwo\n\nthree"})
	})
}

func TestClearQueues(t *testing.T) {
	s := newScript(say("ok"))
	a := newAgent(s, Config{SteeringMode: All, FollowUpMode: All})
	a.Steer(Message{Message: ai.UserText("s")})
	a.FollowUp(Message{Message: ai.UserText("f")})
	equal(t, "peek", texts(a.PeekQueuedMessages()), []string{"s"})
	a.ClearSteeringQueue()
	equal(t, "peek", texts(a.PeekQueuedMessages()), []string{"f"})
	a.ClearFollowUpQueue()
	if a.HasQueuedMessages() {
		t.Fatal("queued after clearing")
	}
	a.Steer(Message{Message: ai.UserText("s")})
	a.FollowUp(Message{Message: ai.UserText("f")})
	a.ClearAllQueues()
	a.Run(context.Background(), task("go"))
	equal(t, "wire", render(s.requests()[0].Messages), []string{"user: go"})
}

func TestSteerFromManyGoroutinesWhileAToolRuns(t *testing.T) {
	var a *Agent
	entered, release := make(chan struct{}), make(chan struct{})
	ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		close(entered)
		<-release
		return TextResult("r"), nil
	})
	s := newScript(call(cl("1", "a")), say("done"))
	a = newAgent(s, Config{Tools: []AgentTool{ta}, SteeringMode: All})
	done := make(chan End)
	go func() { done <- a.Run(context.Background(), task("go")) }()
	<-entered
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.Steer(Message{Message: ai.UserText("x")})
			a.PeekQueuedMessages()
			a.Messages()
			a.Snapshot()
		}()
	}
	wg.Wait()
	close(release)
	within(t, "Run", func() { <-done })
	last := s.requests()[1].Messages
	if n := len(last[len(last)-1].(ai.UserMessage).Text()); n != 10+9*2 { // ten "x" with blank lines
		t.Errorf("last message = %q", last[len(last)-1].(ai.UserMessage).Text())
	}
}

func TestAppendGoesWithTheNextRequestAfterTheTail(t *testing.T) {
	var a *Agent
	ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		a.Steer(Message{Message: ai.UserText("steered")})
		return TextResult("r"), nil
	})
	s := newScript(call(cl("1", "a")), say("done"))
	a = newAgent(s, Config{Tools: []AgentTool{ta},
		FinishTurn: func(_ context.Context, t AgentTurnContext) *AgentTurnDecision {
			if len(t.ToolResults) > 0 {
				a.Append(Message{Message: ai.UserText("appended")})
			}
			return nil
		},
		PrepareNextTurn: func(context.Context, AgentTurnContext) (*AgentLoopTurnUpdate, error) {
			return &AgentLoopTurnUpdate{Messages: []Message{{Message: ai.UserText("prepared")}}}, nil
		}})
	a.Run(context.Background(), task("go"))
	equal(t, "wire", render(s.requests()[1].Messages)[2:], []string{"tool 1: r", "user: appended\n\nprepared\n\nsteered"})
	equal(t, "kinds", kinds(a.Messages())[3:], []string{"custom", "custom", "said", "assistant"})
}
