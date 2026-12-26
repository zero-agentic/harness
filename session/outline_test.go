package session

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/providers"
)

// An outline has a stretch for the start and one for each continue, with
// what began it, how it ended and what it used.
func TestOutlineStretches(t *testing.T) {
	tr, _ := create(t, testHeader())
	met := false
	appendAll(t, tr, msgs(user("m1", kindTask, "<task>open Clock</task> and the screen"))...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}))
	e := MessageEntry(assistant("m2", "done"))
	e.Usage = &Usage{Input: 10, Output: 2}
	appendAll(t, tr, e)
	appendAll(t, tr, msgs(result("m3", "c1", "settled"))...)
	appendAll(t, tr, EndEntry("done", "Opened Clock.", nil))
	appendAll(t, tr, StretchEntry("claude-code"))
	appendAll(t, tr, msgs(user("m4", kindResume, "the screen now"),
		agent.Message{ID: "m5", Kind: agent.KindSaid, From: "claude-code", Message: ai.UserText("and the alarm")})...)
	appendAll(t, tr, SendEntry("m6", []string{"m4", "m5"}))
	appendAll(t, tr, EndEntry("failed", "No alarm.", &met))
	appendAll(t, tr, StretchEntry(""))
	appendAll(t, tr, QueuedEntry(agent.Message{ID: "m7", Message: ai.UserText("try again")}, QueueSteer))

	o, err := ReadOutline(tr.Path(), providers.Normalize)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Stretches) != 3 {
		t.Fatalf("stretches %+v", o.Stretches)
	}
	s0, s1, s2 := o.Stretches[0], o.Stretches[1], o.Stretches[2]
	if s0.Opening != "open Clock" || s0.By != "" || s0.End != "done" || s0.Summary != "Opened Clock." || s0.Results != 1 ||
		s0.Tokens.Input != 10 || s0.Ended.IsZero() || !s0.Started.Equal(testHeader().Created) {
		t.Errorf("first %+v", s0)
	}
	if s1.Opening != "and the alarm" || s1.By != "claude-code" || s1.End != "failed" || s1.Met == nil || *s1.Met || s1.Results != 0 {
		t.Errorf("second %+v", s1)
	}
	if s2.Opening != "" || s2.By != "" || !s2.Ended.IsZero() || s2.Started.IsZero() {
		t.Errorf("third %+v", s2)
	}
	if len(o.Said) != 1 || o.Said[0].ID != "m5" || o.Said[0].From != "claude-code" {
		t.Errorf("said %+v", o.Said)
	}
	if len(o.Pending) != 1 || o.Pending[0].Text() != "try again" || o.Ended {
		t.Errorf("pending %+v ended %v", o.Pending, o.Ended)
	}
}

// Load and ReadOutline agree on a turn the crash cut: a message of the
// person's after it waits again, and is not among those the model read.
func TestCutTurnAgrees(t *testing.T) {
	tr, _ := create(t, testHeader())
	appendAll(t, tr, msgs(user("m1", kindTask, "go"))...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}), QueuedEntry(agent.Message{ID: "m3", Message: ai.UserText("also this")}, QueueSteer))
	appendAll(t, tr, msgs(assistant("m2", "", ai.ToolCall{ID: "a", Name: "t"}), user("m3", agent.KindSaid, "also this"))...)
	l, err := Load(tr.Path(), nil)
	if err != nil || !slices.Equal(idsOf(l.Pending), []string{"m3"}) {
		t.Fatalf("load pending %v, %v", idsOf(l.Pending), err)
	}
	o, err := ReadOutline(tr.Path(), providers.Normalize)
	if err != nil || !slices.Equal(idsOf(o.Pending), []string{"m3"}) || len(o.Said) != 0 {
		t.Fatalf("outline pending %v said %v, %v", idsOf(o.Pending), idsOf(o.Said), err)
	}
}

// A kind of the app's own reads back as the app wrote it, as text the model
// reads.
// A message of the app's kind keeps its details, and the app's changes of
// its state come back in order.
func TestAppKind(t *testing.T) {
	tr, _ := create(t, testHeader())
	note := user("m1", "app_note", "a note")
	note.Details = json.RawMessage(`{"n":1}`)
	appendAll(t, tr, AppEntry(json.RawMessage(`{"n":0}`)), MessageEntry(note), Entry{Type: TypeSend, ID: "m1", Parts: []string{"m1"}},
		AppEntry(json.RawMessage(`{"n":2}`)))
	l, err := Load(tr.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if m := l.Snapshot.Messages; len(m) != 1 || m[0].Kind != "app_note" || m[0].Text() != "a note" || string(m[0].Details) != `{"n":1}` {
		t.Fatalf("messages: %+v", m)
	}
	o, err := ReadOutline(tr.Path(), func(m ai.Model) ai.Model { return m })
	if err != nil {
		t.Fatal(err)
	}
	if len(o.App) != 2 || string(o.App[0]) != `{"n":0}` || string(o.App[1]) != `{"n":2}` {
		t.Errorf("app changes: %s", o.App)
	}
}
