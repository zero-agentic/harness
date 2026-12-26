package session

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/providers"
)

var png = []byte("\x89PNG\r\n\x1a\n-a picture the person shared-")

func testHeader() Header {
	return Header{Agent: "operator", Ref: "t_1", Words: "open Clock", Meta: json.RawMessage(`{"device":"3e8be48e"}`),
		Model:  Model{Provider: providers.Anthropic, API: ai.APIAnthropicMessages, ID: "glm-5", BaseURL: "http://example.invalid"},
		Limits: Limits{Steps: 100, TimeMS: 20 * 60 * 1000, Cost: 2}, Session: "sess", Created: time.Date(2026, 12, 1, 9, 41, 2, 0, time.UTC)}
}

func create(t *testing.T, h Header) (*Transcript, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "transcripts")
	tr, err := Create(dir, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	return tr, dir
}

func appendAll(t *testing.T, tr *Transcript, entries ...Entry) {
	t.Helper()
	for _, e := range entries {
		if err := tr.Append(e); err != nil {
			t.Fatalf("append %s: %v", e.Type, err)
		}
	}
	if err := tr.Sync(); err != nil {
		t.Fatal(err)
	}
}

func user(id string, kind agent.Kind, text string, images ...ai.ImageContent) agent.Message {
	return agent.Message{ID: id, Kind: kind, Message: ai.UserText(text, images...)}
}

func assistant(id, text string, calls ...ai.ToolCall) agent.Message {
	return agent.Message{ID: id, Kind: agent.KindAssistant, Message: turn(text, calls...)}
}

// turn is a turn of the model's of text, if any, and calls.
func turn(text string, calls ...ai.ToolCall) ai.AssistantMessage {
	var m ai.AssistantMessage
	if text != "" {
		m.Content = append(m.Content, ai.TextContent{Text: text})
	}
	for _, c := range calls {
		m.Content = append(m.Content, c)
	}
	return m
}

func result(id, callID, text string, images ...ai.ImageContent) agent.Message {
	return agent.Message{ID: id, Kind: agent.KindToolResult, Message: ai.ToolResult(callID, "", text, false, images...)}
}

func msgs(ms ...agent.Message) []Entry {
	var out []Entry
	for _, m := range ms {
		out = append(out, MessageEntry(m))
	}
	return out
}

func idsOf(ms []agent.Message) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

func readLines(t *testing.T, path string) [][]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.SplitAfter(bytes.TrimSuffix(b, []byte("\n")), []byte("\n"))
}

// The kinds of the app's own messages in these tests.
const (
	kindTask   agent.Kind = "task"
	kindResume agent.Kind = "resume"
	kindGuide  agent.Kind = "guide"
	kindNote   agent.Kind = "note"
	kindNudge  agent.Kind = "nudge"
)
