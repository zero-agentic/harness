package ai

import (
	"strings"
	"testing"
)

// words are a text of n tokens.
func words(n int) string { return strings.Repeat("x", 4*n) }

func TestEstimateTokens(t *testing.T) {
	pic := ImageContent{Data: []byte{1}, MimeType: "image/png"}
	clearedUser := UserText(words(10), ImageContent{})
	clearedUser.Cleared = true
	clearedResult := ToolResult("a", "t", words(500), false, ImageContent{})
	clearedResult.Cleared = true
	tests := []struct {
		name string
		m    Message
		want int64
	}{
		{"a result with a screenshot", ToolResult("a", "t", words(100), false, pic), 100 + 1500},
		{"a cleared result is its placeholder", clearedResult, int64(len(ClearedText)+3) / 4},
		{"the person's pictures", UserText(words(10), pic, pic), 10 + 3000},
		{"a cleared message of the person's", clearedUser, 10 + int64(len(ClearedText)+3)/4},
		{"thinking counts, calls by name and arguments", AssistantMessage{Content: []Content{
			ThinkingContent{Thinking: words(20)}, TextContent{Text: words(5)},
			ToolCall{Name: "tap", Arguments: map[string]any{"x": 1}}, // tap{"x":1}
		}}, 20 + 5 + 3},
	}
	for _, tt := range tests {
		if got := EstimateTokens(tt.m); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestEstimateContext(t *testing.T) {
	said := func(n int, u Usage, stop StopReason) Message {
		return AssistantMessage{Content: []Content{TextContent{Text: words(n)}}, Usage: u, StopReason: stop}
	}
	result := ToolResult("a", "t", words(30), false)
	used := Usage{Input: 900, Output: 100, CacheRead: 1000}
	c := Context{SystemPrompt: words(40), Tools: []Tool{{Name: "tap", Description: "tap", Parameters: map[string]any{}}}} // taptap{}
	for _, tt := range []struct {
		name     string
		messages []Message
		want     int64
	}{
		{"no answer tells it", []Message{UserText(words(100)), said(50, Usage{}, StopReasonStop), result}, 40 + 2 + 100 + 50 + 30},
		{"an answer tells it", []Message{UserText(words(100)), said(50, used, StopReasonToolUse), result}, 2000 + 30},
		{"an answer without usage after it", []Message{said(50, used, StopReasonToolUse), result, said(50, Usage{}, StopReasonStop)}, 2000 + 30 + 50},
		{"a failed answer does not", []Message{UserText(words(100)), said(50, used, StopReasonError)}, 40 + 2 + 100 + 50},
	} {
		c.Messages = tt.messages
		if got := EstimateContext(c); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestAnswerRoom(t *testing.T) {
	for _, tt := range []struct {
		name                 string
		window, most, tokens int
		want                 int
	}{
		{"unknown sizes", 0, 0, 1_000_000, 16_000},
		{"the model's longest", 200_000, 8_000, 100_000, 8_000},
		{"at most 64,000", 1_000_000, 128_000, 100_000, 64_000},
		{"what the window leaves", 200_000, 64_000, 130_000, 200_000 - 130_000 - 19_500},
		{"a wide answer rather than the margin", 200_000, 64_000, 150_000, wideAnswer},
		{"what an almost full window leaves", 200_000, 64_000, 170_000, 200_000 - 170_000 - 4_096},
		{"what a small window leaves", 32_000, 0, 20_000, 32_000 - 20_000 - 2_000},
		{"a full window", 32_000, 0, 40_000, leastAnswer},
	} {
		c := Context{Messages: []Message{UserText(words(tt.tokens))}}
		if got := AnswerRoom(Model{ContextWindow: tt.window, MaxTokens: tt.most}, c); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}
