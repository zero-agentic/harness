package agent

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/ai"
)

// An agent made from a snapshot sends what the one it was taken from sends:
// old results cleared, pictures and the messages no request took included.
func TestSnapshotRoundTripResumesIdentically(t *testing.T) {
	const rounds = 9
	noPictures := ai.Model{API: ai.APIAnthropicMessages, BaseURL: "http://glm.test", ID: "glm-5", Input: []string{ai.InputText}}
	for _, tc := range []struct {
		name  string
		model ai.Model
		stop  string // the call after which the first Run ends
	}{
		{"idle", openAI, ""},
		{"an end leaves guides unsent", openAI, "r6"},
		{"a model that reads no pictures", noPictures, "r7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			look := tool("look", func(_ context.Context, c ai.ToolCall) (AgentToolResult, error) {
				return TextResult("result "+c.ID+strings.Repeat(".", 25_000), png(c.ID)), nil
			})
			start := func(snap *Snapshot, stop string, steps ...step) (*Agent, *script) {
				var a *Agent
				s := newScript(steps...)
				guide := guides(&a, func(r ai.ToolResultMessage) string { return "guide " + r.ToolCallID })
				a = newAgent(s, Config{Model: tc.model, Tools: []AgentTool{look}, Snapshot: snap,
					FinishTurn: func(ctx context.Context, turn AgentTurnContext) *AgentTurnDecision {
						guide(ctx, turn)
						if len(turn.ToolResults) > 0 && turn.ToolResults[0].ToolCallID == stop {
							return &AgentTurnDecision{Action: ActionEnd}
						}
						return nil
					}})
				return a, s
			}
			next := []step{call(cl("next", "look")), say("end")}
			var steps []step
			for i := range rounds {
				steps = append(steps, call(cl(fmt.Sprint("r", i), "look")))
			}
			a, s := start(nil, tc.stop, append(steps, say("end"))...)
			if end := a.Run(context.Background(), task("task")); end.Reason != Idle {
				t.Fatalf("end = %+v", end)
			}
			snap := a.Snapshot()
			if !slices.ContainsFunc(snap.Wire, func(m ai.Message) bool { return wm(m).Cleared() }) {
				t.Fatal("nothing was cleared")
			}
			b, sb := start(&snap, "", next...)
			if !slices.Equal(texts(a.tail), texts(b.tail)) || (len(b.tail) > 0) != (tc.stop != "") {
				t.Errorf("unsent parts: %q restored as %q", texts(a.tail), texts(b.tail))
			}
			s.steps, s.reqs = next, nil
			for _, x := range []*Agent{a, b} {
				x.Steer(Message{Message: ai.UserText("and this", png("q"))})
				x.Run(context.Background(), Message{Kind: kindResume, Message: ai.UserText("continue")})
			}
			if len(s.requests()) != 2 || !reflect.DeepEqual(s.requests(), sb.requests()) {
				t.Errorf("%d requests, restored %d, or they differ", len(s.requests()), len(sb.requests()))
			}
			sa, sb2 := a.Snapshot(), b.Snapshot()
			if !reflect.DeepEqual(sa.Wire, sb2.Wire) || !slices.Equal(sa.IDs, sb2.IDs) || len(sa.Messages) != len(sb2.Messages) {
				t.Errorf("snapshots differ:\n a %q %q\n b %q %q", render(sa.Wire), sa.IDs, render(sb2.Wire), sb2.IDs)
			}
		})
	}
}

func TestSnapshotIsACopy(t *testing.T) {
	s := newScript(say("hi"))
	a := newAgent(s, Config{})
	a.Run(context.Background(), task("go"))
	snap := a.Snapshot()
	snap.Wire[0] = ai.UserText("changed")
	snap.IDs[0] = "x"
	snap.Messages[0].Message = ai.UserText("changed")
	if wm(a.Snapshot().Wire[0]).Text() != "go" || a.Snapshot().IDs[0] != "m1" || a.Messages()[0].Text() != "go" {
		t.Error("the snapshot shares memory with the agent")
	}
	// The counter goes on after the snapshot's highest id.
	b := newAgent(newScript(), Config{Snapshot: &Snapshot{Messages: []Message{{ID: "m41"}}, Wire: []ai.Message{ai.UserMessage{}}, IDs: []string{"m7"}}})
	if m := b.Steer(Message{}); m.ID != "m42" {
		t.Errorf("id = %s", m.ID)
	}
	// And after a message cleared unread, which no snapshot holds.
	gone := b.Steer(Message{})
	b.ClearAllQueues()
	snap = b.Snapshot()
	if m := newAgent(newScript(), Config{Snapshot: &snap}).Steer(Message{}); m.ID == gone.ID {
		t.Errorf("the id %s of a message taken back came again", m.ID)
	}
}
