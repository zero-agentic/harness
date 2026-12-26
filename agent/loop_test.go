package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/zero-agentic/harness/ai"
)

func TestIdleAfterAPlainAnswer(t *testing.T) {
	s := newScript(say("hello"))
	a := newAgent(s, Config{System: "sys", Session: "sess", Tools: []AgentTool{tool("a", nil)}})
	end := a.Run(context.Background(), task("do it"))
	if end.Reason != Idle || end.Err != nil {
		t.Fatalf("end = %+v", end)
	}
	r := s.requests()[0]
	if r.SystemPrompt != "sys" || r.SessionID != "sess" || len(r.Tools) != 1 || r.Tools[0].Name != "a" {
		t.Errorf("request = %+v", r)
	}
	equal(t, "wire", render(r.Messages), []string{"user: do it"})
	msgs := a.Messages()
	equal(t, "kinds", kinds(msgs), []string{"task", "assistant"})
	if msgs[0].ID != "m1" || msgs[1].ID != "m2" || msgs[1].Text() != "hello" || msgs[0].At.IsZero() {
		t.Errorf("messages = %+v", msgs)
	}
}

func TestFinishTurn(t *testing.T) {
	t.Run("continue with a message, then end", func(t *testing.T) {
		var asked int
		var turns []AgentTurnContext
		s := newScript(say("one"), say("two"), say("never"))
		a := newAgent(s, Config{
			FinishTurn: func(_ context.Context, tc AgentTurnContext) *AgentTurnDecision {
				asked++
				turns = append(turns, tc)
				if asked == 1 {
					return &AgentTurnDecision{Action: ActionContinue}
				}
				return &AgentTurnDecision{Action: ActionEnd}
			},
			PrepareNextTurn: func(context.Context, AgentTurnContext) (*AgentLoopTurnUpdate, error) {
				return &AgentLoopTurnUpdate{Messages: []Message{{Kind: kindNudge, Message: ai.UserText("go on or finish")}}}, nil
			},
		})
		ev := watch(a)
		end := a.Run(context.Background(), task("go"))
		if end.Reason != Idle || len(s.requests()) != 2 {
			t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
		}
		equal(t, "second wire", render(s.requests()[1].Messages), []string{"user: go", "assistant: one", "user: go on or finish"})
		equal(t, "kinds", kinds(a.Messages()), []string{"task", "assistant", "nudge", "assistant"})
		equal(t, "events", ev.names()[4:6], []string{"added:nudge", "turnstart"})
		equal(t, "turn", kinds(turns[1].NewMessages), []string{"task", "assistant", "nudge", "assistant"})
		if turns[0].Message.Text() != "one" || len(turns[0].Context.Messages) != 2 {
			t.Errorf("first turn = %+v", turns[0])
		}
	})
	t.Run("continue with nothing new", func(t *testing.T) {
		var asked int
		s := newScript(say("one"), say("two"))
		a := newAgent(s, Config{FinishTurn: func(context.Context, AgentTurnContext) *AgentTurnDecision {
			if asked++; asked == 1 {
				return &AgentTurnDecision{Action: ActionContinue}
			}
			return nil
		}})
		if end := a.Run(context.Background(), task("go")); end.Reason != Idle || len(s.requests()) != 2 {
			t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
		}
	})
	t.Run("continue is met by the calls' next request", func(t *testing.T) {
		s := newScript(call(cl("1", "a")), say("done"), say("never"))
		a := newAgent(s, Config{Tools: []AgentTool{tool("a", nil)}, FinishTurn: func(_ context.Context, tc AgentTurnContext) *AgentTurnDecision {
			if len(tc.ToolResults) > 0 {
				return &AgentTurnDecision{Action: ActionContinue}
			}
			return nil
		}})
		a.Run(context.Background(), task("go"))
		if n := len(s.requests()); n != 2 {
			t.Errorf("%d requests", n)
		}
	})
	t.Run("end after calls polls nothing", func(t *testing.T) {
		var a *Agent
		s := newScript(call(cl("1", "a")).with(func() { a.Steer(Message{Message: ai.UserText("late")}) }), say("never"))
		a = newAgent(s, Config{Tools: []AgentTool{tool("a", nil)}, FinishTurn: func(context.Context, AgentTurnContext) *AgentTurnDecision {
			return &AgentTurnDecision{Action: ActionEnd}
		}})
		if end := a.Run(context.Background(), task("go")); end.Reason != Idle || len(s.requests()) != 1 || !a.HasQueuedMessages() {
			t.Errorf("end = %+v, %d requests, queued %v", end, len(s.requests()), a.HasQueuedMessages())
		}
	})
	t.Run("one follow-up per turn without calls", func(t *testing.T) {
		s := newScript(say("one"), say("two"), say("three"))
		a := newAgent(s, Config{})
		a.FollowUp(Message{Message: ai.UserText("f1")})
		a.FollowUp(Message{Message: ai.UserText("f2")})
		ev := watch(a)
		end := a.Run(context.Background(), task("go"))
		if end.Reason != Idle || len(s.requests()) != 3 {
			t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
		}
		equal(t, "wire", render(s.requests()[2].Messages), []string{"user: go", "assistant: one", "user: f1", "assistant: two", "user: f2"})
		if n := ev.names(); n[4] != "added:said" {
			t.Errorf("events = %q", n)
		}
	})
	t.Run("every follow-up at once in all mode", func(t *testing.T) {
		s := newScript(say("one"), say("two"))
		a := newAgent(s, Config{FollowUpMode: All})
		a.FollowUp(Message{Message: ai.UserText("f1")})
		a.FollowUp(Message{Message: ai.UserText("f2")})
		if end := a.Run(context.Background(), task("go")); end.Reason != Idle || len(s.requests()) != 2 {
			t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
		}
		equal(t, "wire", render(s.requests()[1].Messages), []string{"user: go", "assistant: one", "user: f1\n\nf2"})
	})
}

func TestCanContinue(t *testing.T) {
	s := newScript(say("ok"))
	a := newAgent(s, Config{})
	if a.CanContinue() {
		t.Error("an empty agent can continue")
	}
	a.Run(context.Background(), task("go"))
	if a.CanContinue() {
		t.Error("it can continue after an answer with nothing to send")
	}
	a.FollowUp(Message{Message: ai.UserText("more")})
	if !a.CanContinue() {
		t.Error("it cannot continue with a follow-up queued")
	}
}

func TestMessageEndReplacesTheAnswer(t *testing.T) {
	s := newScript(say("raw"), say("next"))
	a := newAgent(s, Config{})
	a.Subscribe(func(e Event) {
		if e, ok := e.(MessageEnd); ok && e.Message.Text() == "raw" {
			e.Replace(ai.AssistantMessage{Content: []ai.Content{ai.TextContent{Text: "replaced"}}, StopReason: ai.StopReasonStop})
		}
	})
	a.Run(context.Background(), task("go"))
	a.Run(context.Background(), task("again"))
	equal(t, "wire", render(s.requests()[1].Messages), []string{"user: go", "assistant: replaced", "user: again"})
}

func TestFinishTurnAfterATerminatingBatch(t *testing.T) {
	ta := tool("a", func(context.Context, ai.ToolCall) (AgentToolResult, error) {
		r := TextResult("t")
		r.Terminate = true
		return r, nil
	})
	var asked []AgentTurnContext
	s := newScript(call(cl("1", "a")), say("after"))
	a := newAgent(s, Config{Tools: []AgentTool{ta}, FinishTurn: func(_ context.Context, t AgentTurnContext) *AgentTurnDecision {
		asked = append(asked, t)
		if len(asked) == 1 {
			return &AgentTurnDecision{Action: ActionContinue}
		}
		return nil
	}})
	// continue makes one more request, as after any turn.
	if end := a.Run(context.Background(), task("go")); end.Reason != Idle || len(s.requests()) != 2 {
		t.Fatalf("end = %+v after %d requests", end, len(s.requests()))
	}
	if len(asked) != 2 || len(asked[0].ToolResults) != 1 || asked[0].ToolResults[0].Text() != "t" {
		t.Errorf("FinishTurn asked with %+v", asked)
	}
}

func TestOneRunAtATime(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	s := newScript(func(context.Context, request) (*answered, error) {
		close(entered)
		<-release
		return &answered{Message: reply("done")}, nil
	})
	a := newAgent(s, Config{})
	ev := watch(a)
	done := make(chan End)
	go func() { done <- a.Run(context.Background(), task("go")) }()
	<-entered
	end := a.Run(context.Background(), task("again"))
	if end.Reason != Failed || !errors.Is(end.Err, ErrRunning) {
		t.Errorf("end = %+v", end)
	}
	close(release)
	within(t, "Run", func() {
		if end := <-done; end.Reason != Idle {
			t.Errorf("first Run: %+v", end)
		}
	})
	n := 0
	for _, name := range ev.names() {
		if name == "runend:idle" || name == "runend:failed" {
			n++
		}
	}
	if n != 1 || len(s.requests()) != 1 {
		t.Errorf("events = %q, %d requests", ev.names(), len(s.requests()))
	}
	s.steps = []step{say("ok")}
	if end := a.Run(context.Background(), task("after")); end.Reason == Failed {
		t.Errorf("a Run after the first: %+v", end)
	}
}

func TestFinishTurnOfAFailedRequest(t *testing.T) {
	var turns []AgentTurnContext
	a := newAgent(newScript(call(cl("1", "a"))), Config{
		Tools: []AgentTool{tool("a", nil)},
		FinishTurn: func(_ context.Context, t AgentTurnContext) *AgentTurnDecision {
			turns = append(turns, t)
			return &AgentTurnDecision{Action: ActionContinue}
		},
	})
	end := a.Run(context.Background(), task("go"))
	if end.Reason != Failed || len(turns) != 2 {
		t.Fatalf("end = %+v after %d turns", end, len(turns))
	}
	if turns[0].Err != nil || len(turns[0].ToolResults) != 1 {
		t.Errorf("first turn = %+v", turns[0])
	}
	if !errors.Is(turns[1].Err, end.Err) || len(turns[1].ToolResults) != 0 {
		t.Errorf("failed turn = %+v", turns[1])
	}
}
