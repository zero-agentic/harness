package api

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/zero-agentic/harness/ai"
)

func TestGeminiBefore3(t *testing.T) {
	for id, want := range map[string]bool{
		"gemini-2.5-flash": true, "vendor-gemini-2.5-flash": true, "gemini-1.5-pro": true,
		"gemini-3-pro-preview": false, "gemini-3.5-flash-lite": false, "randomprefix-gemini-4-argon": false, "gemini-10-x": false,
		"gemini-helium": false, "gemini-flash-latest": false, "gemma-4-31b-it": false,
	} {
		if got := geminiBefore3(id); got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
}

// A model before 3 thinks within a budget of tokens, a later one at a
// level; one that cannot stop thinking goes at its lowest.
func TestGoogleThinking(t *testing.T) {
	cannotStop := ai.ThinkingLevelMap{ai.ThinkingOff: nil, ai.ThinkingMinimal: nil}
	for _, tt := range []struct {
		id    string
		level ai.ThinkingLevel
		of    ai.ThinkingLevelMap
		want  string
	}{
		{"gemini-2.5-pro", ai.ThinkingHigh, nil, `{"includeThoughts":true,"thinkingBudget":32768}`},
		{"gemini-2.5-flash-lite", ai.ThinkingMinimal, nil, `{"includeThoughts":true,"thinkingBudget":512}`},
		{"gemini-2.5-flash", ai.ThinkingOff, nil, `{"thinkingBudget":0}`},
		{"gemini-4-hydrogen", ai.ThinkingXHigh, ai.ThinkingLevelMap{ai.ThinkingXHigh: str("xhigh")}, `{"includeThoughts":true,"thinkingLevel":"XHIGH"}`},
		{"gemini-4-hydrogen", ai.ThinkingOff, cannotStop, `{"includeThoughts":true,"thinkingLevel":"LOW"}`},
		{"gemini-4-hydrogen", "", nil, `null`},
	} {
		r := request{Model: ai.Model{ID: tt.id, Reasoning: true, ThinkingLevelMap: tt.of}, Options: ai.Options{Thinking: tt.level}}
		if got, _ := json.Marshal(googleThinking(r)); string(got) != tt.want {
			t.Errorf("%s at %q: %s, want %s", tt.id, tt.level, got, tt.want)
		}
	}
}

// A signature goes back on the part it came on, an empty one too; an empty
// part without one does not go.
func TestGoogleTurnKeepsSignatures(t *testing.T) {
	got, _ := json.Marshal(googleTurn(ai.AssistantMessage{Content: []ai.Content{
		ai.ThinkingContent{ThinkingSignature: "c2ln"}, ai.TextContent{Text: " "}, ai.TextContent{TextSignature: "c2ln"},
		ai.ToolCall{ID: "c1", Name: "tap", ThoughtSignature: "c2ln"},
	}}, false))
	want := `[{"text":"","thought":true,"thoughtSignature":"c2ln"},{"text":"","thoughtSignature":"c2ln"},` +
		`{"functionCall":{"id":"c1","name":"tap","args":{}},"thoughtSignature":"c2ln"}]`
	if string(got) != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}

// Only a const of a schema becomes an enum: not a property of that name,
// nor data.
func TestConstAsEnum(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"const": map[string]any{"const": "a"},
			"any":   map[string]any{"anyOf": []any{map[string]any{"const": 1.0}, map[string]any{"const": nil}}},
			"both":  map[string]any{"const": "a", "enum": []any{"a", "b"}},
		},
		"default": map[string]any{"const": "kept"},
	}
	want := map[string]any{
		"properties": map[string]any{
			"const": map[string]any{"enum": []any{"a"}},
			"any":   map[string]any{"anyOf": []any{map[string]any{"enum": []any{1.0}}, map[string]any{"const": nil}}},
			"both":  map[string]any{"const": "a", "enum": []any{"a", "b"}},
		},
		"default": map[string]any{"const": "kept"},
	}
	if got := constAsEnum(schema, false); !reflect.DeepEqual(got, want) {
		t.Errorf("%v\nwant %v", got, want)
	}
	if _, ok := schema["properties"].(map[string]any)["const"].(map[string]any)["const"]; !ok {
		t.Error("the tool's own schema changed")
	}
}

// Gemini before 3 names no calls: each gets an id of its own, which a
// repeated name does not share.
func TestGoogleCallIDs(t *testing.T) {
	msg, err := readSSE(readGoogle, `data: {"candidates":[{"content":{"parts":[{"functionCall":{"name":"a"}},{"functionCall":{"name":"b"}},`+
		`{"functionCall":{"id":"x","name":"c"}},{"functionCall":{"id":"x","name":"d"}}]},"finishReason":"STOP"}]}`+"\n\n")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range msg.ToolCalls() {
		if !callIDPattern.MatchString(c.ID) || seen[c.ID] {
			t.Errorf("the id of %s: %q", c.Name, c.ID)
		}
		seen[c.ID] = true
	}
	if len(seen) != 4 || !seen["x"] {
		t.Errorf("ids: %v", seen)
	}
}
