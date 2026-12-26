package session

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/api/apitest"
	"github.com/zero-agentic/harness/ai/providers"
)

// A conversation written as the harness writes it comes back as the wire
// the agent needs.
func TestWriteAndLoad(t *testing.T) {
	tr, _ := create(t, testHeader())
	tap := ai.ToolCall{ID: "c1", Name: "phone_tap", Arguments: map[string]any{"x": float64(1), "intent": "Open <Clock> & go"}}
	appendAll(t, tr, msgs(user("m1", kindTask, "Open Clock", ai.ImageContent{Data: png, MimeType: "image/png"}))...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}))
	appendAll(t, tr, msgs(
		assistant("m2", "ok", tap),
		result("m3", "c1", "settled\nClock", ai.ImageContent{Data: []byte("a screenshot")}),
		user("m4", kindGuide, "About Clock"),
	)...)
	appendAll(t, tr, SendEntry("m4", []string{"m4"}))
	appendAll(t, tr, msgs(
		assistant("m5", "done"),
		agent.Message{ID: "m6", Kind: agent.KindSaid, From: "person", Quotes: []string{"done"}, Message: ai.UserText("and the alarm?")},
	)...)
	appendAll(t, tr, SendEntry("m6", []string{"m6"}))
	appendAll(t, tr, msgs(user("m7", kindNote, "a note nobody sent"))...)

	l, err := Load(tr.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	wantWire := []ai.Message{
		ai.UserText("Open Clock", ai.ImageContent{Data: png, MimeType: "image/png"}),
		turn("ok", tap),
		ai.ToolResult("c1", "", "settled\nClock", false),
		ai.UserText("About Clock"),
		turn("done"),
		ai.UserText("and the alarm?"),
	}
	if !reflect.DeepEqual(l.Snapshot.Wire, wantWire) {
		t.Errorf("wire:\n got %+v\nwant %+v", l.Snapshot.Wire, wantWire)
	}
	if got := l.Snapshot.IDs; !slices.Equal(got, []string{"m1", "m2", "m3", "m4", "m5", "m6"}) {
		t.Errorf("ids %v", got)
	}
	if got := idsOf(l.Snapshot.Messages); !slices.Equal(got, []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7"}) {
		t.Errorf("log %v", got)
	}
	if len(l.Pending) != 0 {
		t.Errorf("pending %v", idsOf(l.Pending))
	}
	said := l.Snapshot.Messages[5]
	if said.Kind != agent.KindSaid || said.From != "person" || !slices.Equal(said.Quotes, []string{"done"}) {
		t.Errorf("said %+v", said)
	}
	if l.Snapshot.Session != "sess" {
		t.Errorf("snapshot %+v", l.Snapshot)
	}
	if h := l.Header; h.ID != tr.Header().ID || h.Words != "open Clock" || h.Model.ID != "glm-5" || h.Limits.Steps != 100 || h.Version != Version || !h.Created.Equal(testHeader().Created) {
		t.Errorf("header %+v", h)
	}
	if l.Turns != 2 || l.Results != 1 || l.Ended {
		t.Errorf("info %+v", l.Info)
	}
}

// The request built from a loaded conversation is the one built from the
// live one, with the model's own blocks (signed thinking included) as the
// API gave them.
func TestLoadedRequestEqualsLive(t *testing.T) {
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, b)
		apitest.Write(w, r, http.StatusOK, `{"content":[{"type":"thinking","thinking":"hm <b> & c","signature":"EqQBCkYI+/=="},`+
			`{"type":"text","text":"a < b & c > d   😀"},`+
			`{"type":"tool_use","id":"toolu_1","name":"phone_tap","input":{"x":1,"label":"<ok> & more"}}],`+
			`"stop_reason":"tool_use","usage":{"input_tokens":5,"output_tokens":7}}`)
	}))
	defer srv.Close()
	model := ai.Model{Provider: providers.CustomAnthropic, API: ai.APIAnthropicMessages, ID: "glm-5", BaseURL: srv.URL}
	send := func(msgs []ai.Message) ai.AssistantMessage {
		t.Helper()
		turn, err := providers.NewModels().Complete(t.Context(), model, ai.Context{SystemPrompt: "sys",
			Tools: []ai.Tool{{Name: "phone_tap", Description: "tap", Parameters: map[string]any{"type": "object"}}}, Messages: msgs}, ai.Options{APIKey: "k", SessionID: "sess", HTTPClient: srv.Client()})
		if err != nil {
			t.Fatal(err)
		}
		return turn
	}

	first := ai.UserText("Open <Clock> & go", ai.ImageContent{Data: png, MimeType: "image/png"})
	answer := send([]ai.Message{first})
	live := []ai.Message{first, answer,
		ai.ToolResult("toolu_1", "", "settled <ok> & 'q'", false),
		ai.UserText("next")}
	send(live)

	tr, _ := create(t, testHeader())
	taskMsg := user("m1", kindTask, first.Text(), first.Images()...)
	asst := agent.Message{ID: "m2", Kind: agent.KindAssistant, Message: answer}
	appendAll(t, tr, msgs(taskMsg)...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}))
	appendAll(t, tr, msgs(asst, result("m3", "toolu_1", "settled <ok> & 'q'"), user("m4", agent.KindSaid, "next"))...)
	appendAll(t, tr, SendEntry("m4", []string{"m4"}))
	l, err := Load(tr.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	send(l.Snapshot.Wire)
	if len(bodies) != 3 {
		t.Fatalf("%d requests", len(bodies))
	}
	if !bytes.Equal(bodies[1], bodies[2]) {
		t.Errorf("the requests differ:\n live  %s\n  load %s", bodies[1], bodies[2])
	}
	if !bytes.Contains(bodies[2], []byte("EqQBCkYI+/==")) || !bytes.Contains(bodies[2], []byte("<ok> & more")) {
		t.Errorf("the model's blocks are not in the request: %s", bodies[2])
	}
}

// Clear marks come back on the messages they name, and a cleared
// message of the person's has no picture bytes.
func TestClearMarks(t *testing.T) {
	tr, _ := create(t, testHeader())
	appendAll(t, tr, msgs(user("m1", kindTask, "go", ai.ImageContent{Data: png, MimeType: "image/png"}))...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}))
	appendAll(t, tr, msgs(assistant("m2", "", ai.ToolCall{ID: "c1", Name: "t"}), result("m3", "c1", "r1"))...)
	appendAll(t, tr, SendEntry("m4", nil))
	appendAll(t, tr, msgs(assistant("m5", "", ai.ToolCall{ID: "c2", Name: "t"}), result("m6", "c2", "r2"))...)
	appendAll(t, tr, ClearEntry([]string{"m3", "m1"}))
	appendAll(t, tr, SendEntry("m7", nil))

	l, err := Load(tr.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var cleared []string
	for i, w := range l.Snapshot.Wire {
		if m := (agent.Message{Message: w}); m.Cleared() {
			cleared = append(cleared, l.Snapshot.IDs[i])
		}
	}
	if !slices.Equal(cleared, []string{"m1", "m3"}) {
		t.Errorf("cleared %v", cleared)
	}
	if got := l.Snapshot.Wire[0].(ai.UserMessage).Images(); !reflect.DeepEqual(got, []ai.ImageContent{{MimeType: "image/png"}}) {
		t.Errorf("the cleared message keeps %+v", got)
	}
	if got := l.Snapshot.Messages[0].Images(); !reflect.DeepEqual(got, []ai.ImageContent{{MimeType: "image/png"}}) {
		t.Errorf("the log's message keeps %+v", got)
	}
	if !l.Snapshot.Messages[2].Cleared() {
		t.Error("the cleared result is not marked in the log")
	}
	// A send without parts is still a user message.
	if m, ok := l.Snapshot.Wire[3].(ai.UserMessage); !ok || m.Text() != "" {
		t.Errorf("an empty send: %+v", m)
	}
}

// A file of another version is refused by every reader.
func TestOtherVersionRefused(t *testing.T) {
	tr, _ := create(t, testHeader())
	tr.Close()
	b, err := os.ReadFile(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	old := bytes.Replace(b, []byte(`"version":2`), []byte(`"version":1`), 1)
	if err := os.WriteFile(tr.Path(), old, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(tr.Path()); err == nil {
		t.Error("Open")
	}
	if _, err := Load(tr.Path(), nil); err == nil {
		t.Error("Load")
	}
	if _, err := Peek(tr.Path()); err == nil {
		t.Error("Peek")
	}
	if _, err := ReadOutline(tr.Path(), providers.Normalize); err == nil {
		t.Error("ReadOutline")
	}
}

// A summary may be in a transcript: it is read as a part of a send.
func TestSummaryKind(t *testing.T) {
	tr, _ := create(t, testHeader())
	appendAll(t, tr, msgs(
		user("m1", agent.KindSummary, "Earlier: Clock was opened."),
		user("m2", agent.KindSaid, "next"),
	)...)
	appendAll(t, tr, SendEntry("m1", []string{"m1", "m2"}))
	var got []agent.Kind
	l, err := Load(tr.Path(), func(parts []agent.Message) ai.UserMessage {
		var texts []string
		for _, p := range parts {
			got = append(got, p.Kind)
			texts = append(texts, p.Text())
		}
		return ai.UserText(strings.Join(texts, " | "))
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []agent.Kind{agent.KindSummary, agent.KindSaid}) {
		t.Errorf("parts %v", got)
	}
	if m := l.Snapshot.Wire[0].(ai.UserMessage); m.Text() != "Earlier: Clock was opened. | next" {
		t.Errorf("wire %+v", m)
	}
	if k := l.Snapshot.Messages[0].Kind; k != agent.KindSummary {
		t.Errorf("kind %q", k)
	}
}

// A turn the crash cut between its calls and their results is left out.
func TestIncompleteTurnIsLeftOut(t *testing.T) {
	tr, _ := create(t, testHeader())
	appendAll(t, tr, msgs(user("m1", kindTask, "go"))...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}))
	appendAll(t, tr, msgs(assistant("m2", "", ai.ToolCall{ID: "a", Name: "t"}), result("m3", "a", "ra"))...)
	appendAll(t, tr, SendEntry("m4", nil))
	appendAll(t, tr, msgs(assistant("m5", "", ai.ToolCall{ID: "b", Name: "t"}, ai.ToolCall{ID: "c", Name: "t"}), result("m6", "b", "rb"))...)
	l, err := Load(tr.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Snapshot.IDs; !slices.Equal(got, []string{"m1", "m2", "m3", "m4"}) {
		t.Errorf("ids %v", got)
	}
	if got := idsOf(l.Snapshot.Messages); !slices.Equal(got, []string{"m1", "m2", "m3"}) {
		t.Errorf("log %v", got)
	}
	// The turn is whole once both of its calls have an answer.
	appendAll(t, tr, msgs(result("m7", "c", "rc"))...)
	l, err = Load(tr.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Snapshot.IDs; !slices.Equal(got, []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7"}) {
		t.Errorf("ids %v", got)
	}
}

// The model's blocks come back as they were, signed thinking that is not
// ASCII included: a signature holds for the exact text.
func TestBlocksRoundTrip(t *testing.T) {
	tr, _ := create(t, testHeader())
	am := ai.AssistantMessage{API: ai.APIAnthropicMessages, Provider: "anthropic", Model: "claude-opus-5-5", StopReason: ai.StopReasonToolUse,
		Content: ai.Contents{
			ai.ThinkingContent{Thinking: "Écran d’accueil — «réglages» 😀 a < b && c > d  ", ThinkingSignature: "EqQBCkYIBxgC+/aZ=="},
			ai.ThinkingContent{Thinking: "[Reasoning redacted]", ThinkingSignature: "EmwKAhgB", Redacted: true},
			ai.TextContent{Text: "x<y &   <>&", TextSignature: `{"v":1,"id":"msg_1"}`},
			ai.ToolCall{ID: "t", Name: "n", Arguments: map[string]any{"k": "<&>"}, ThoughtSignature: `{"google":{"thought_signature":"c2ln"}}`},
			ai.OpaqueContent{JSON: json.RawMessage(`{"type":"fallback","model":"claude-opus-5"}`)},
		}}
	appendAll(t, tr, msgs(user("m1", kindTask, "go"))...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}))
	appendAll(t, tr, msgs(agent.Message{ID: "m2", Kind: agent.KindAssistant, Message: am}, result("m3", "t", "ok"))...)
	file, _ := os.ReadFile(tr.Path())
	if !bytes.Contains(file, []byte("«réglages» 😀 a < b && c > d")) {
		t.Errorf("the file escapes the thinking:\n%s", file)
	}
	l, err := Load(tr.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Snapshot.Wire[1].(ai.AssistantMessage); !reflect.DeepEqual(got, am) {
		t.Errorf("loaded\n%#v\nwant\n%#v", got, am)
	}
}
