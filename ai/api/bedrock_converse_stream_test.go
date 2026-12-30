package api

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/api/apitest"
)

// converse is a stream of ConverseStream: each event's type and payload.
func converse(events ...[2]string) string {
	var b []byte
	for _, e := range events {
		b = append(b, apitest.AWSMessage(map[string]string{":message-type": "event", ":event-type": e[0]}, []byte(e[1]))...)
	}
	return string(b)
}

func TestReadBedrock(t *testing.T) {
	msg, err := readSSE(readBedrock, converse(
		[2]string{"messageStart", `{"role":"assistant","p":"abcd"}`},
		[2]string{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"text":"Look "}}}`},
		[2]string{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"text":"first."}}}`},
		[2]string{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"signature":"sig"}}}`},
		[2]string{"contentBlockStop", `{"contentBlockIndex":0}`},
		[2]string{"contentBlockDelta", `{"contentBlockIndex":1,"delta":{"text":"Tapping."}}`},
		[2]string{"contentBlockStop", `{"contentBlockIndex":1}`},
		[2]string{"contentBlockStart", `{"contentBlockIndex":2,"start":{"toolUse":{"toolUseId":"tooluse_1","name":"tap"}}}`},
		[2]string{"contentBlockDelta", `{"contentBlockIndex":2,"delta":{"toolUse":{"input":"{\"ref\":"}}}`},
		[2]string{"contentBlockDelta", `{"contentBlockIndex":2,"delta":{"toolUse":{"input":"3}"}}}`},
		[2]string{"contentBlockStop", `{"contentBlockIndex":2}`},
		[2]string{"messageStop", `{"stopReason":"tool_use"}`},
		[2]string{"metadata", `{"usage":{"inputTokens":10,"outputTokens":5,"cacheReadInputTokens":100,"cacheWriteInputTokens":7,"totalTokens":122}}`},
	))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(ai.Contents(msg.Content))
	want := `[{"type":"thinking","thinking":"Look first.","thinkingSignature":"sig"},{"type":"text","text":"Tapping."},` +
		`{"type":"toolCall","id":"tooluse_1","name":"tap","arguments":{"ref":3}}]`
	if string(got) != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	if msg.StopReason != ai.StopReasonToolUse || msg.Usage != (ai.Usage{Input: 10, Output: 5, CacheRead: 100, CacheWrite: 7, TotalTokens: 122}) {
		t.Errorf("%s, %+v", msg.StopReason, msg.Usage)
	}
}

// Encrypted reasoning comes in pieces of bytes, and goes back whole.
func TestBedrockRedactedReasoning(t *testing.T) {
	msg, err := readSSE(readBedrock, converse(
		[2]string{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"redactedContent":"YQ=="}}}`},
		[2]string{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"redactedContent":"YmM="}}}`},
		[2]string{"contentBlockStop", `{"contentBlockIndex":0}`},
		[2]string{"messageStop", `{"stopReason":"end_turn"}`},
	))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(bedrockTurn(msg, false, false)); string(got) != `[{"reasoningContent":{"redactedContent":"YWJj"}}]` {
		t.Errorf("%s", got)
	}
}

func TestBedrockStreamErrors(t *testing.T) {
	exception := func(typ, message string) string {
		return string(apitest.AWSMessage(map[string]string{":message-type": "exception", ":exception-type": typ}, []byte(`{"message":"`+message+`"}`)))
	}
	for _, tt := range []struct {
		name, body string
		kind       ai.ErrorKind
	}{
		{"throttled", exception("throttlingException", "Too many tokens, please wait."), ai.ErrRate},
		{"too long", exception("validationException", "Input is too long for requested model."), ai.ErrOverflow},
		{"the model's own error", exception("modelStreamErrorException", "The model failed."), ai.ErrServer},
		{"cut off", converse([2]string{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"Tap"}}`}), ai.ErrUnreachable},
		{"broken", converse([2]string{"messageStop", `{"stopReason":"end_turn"}`})[:20], ai.ErrBadAnswer},
		{"a call it could not write", converse([2]string{"messageStop", `{"stopReason":"malformed_tool_use"}`}), ai.ErrServer},
	} {
		if _, err := readSSE(readBedrock, tt.body); !errors.Is(err, tt.kind) {
			t.Errorf("%s: %v, want %s", tt.name, err, tt.kind)
		}
	}
}

func TestClaudeOnBedrock(t *testing.T) {
	for _, tt := range []struct {
		id, name string
		want     int
	}{
		{"global.anthropic.claude-opus-5-6-v1:0", "", 56},
		{"anthropic.claude-sonnet-5", "", 50},
		{"us.anthropic.claude-opus-4-20250514-v1:0", "", 40},
		{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", "", 45},
		{"anthropic.claude-3-7-sonnet-20250219-v1:0", "", 37},
		{"anthropic.claude-v2:1", "", 1},
		{"arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc", "Claude Opus 5.6", 56},
		{"amazon.nova-pro-v1:0", "", 0},
	} {
		if got := claudeOnBedrock(ai.Model{ID: tt.id, Name: tt.name}); got != tt.want {
			t.Errorf("%s %q: %d", tt.id, tt.name, got)
		}
	}
}

// The thinking is in the words of each model's vendor.
func TestBedrockThinking(t *testing.T) {
	efforts := ai.ThinkingLevelMap{ai.ThinkingOff: str("none"), ai.ThinkingHigh: str("high")}
	const adaptive = `{"anthropic_beta":["thinking-binding-controls-2026-08-01"],"output_config":{"effort":"high"},` +
		`"thinking":{"block_binding":{"prefix_mismatch_behavior":"drop_block"},"display":"summarized","type":"adaptive"}}`
	for _, tt := range []struct {
		id    string
		level ai.ThinkingLevel
		of    ai.ThinkingLevelMap
		want  string
	}{
		{"anthropic.claude-opus-4-8", ai.ThinkingHigh, nil, adaptive},
		{"anthropic.claude-opus-4-6-v1", ai.ThinkingHigh, nil, `{"output_config":{"effort":"high"},"thinking":{"display":"summarized","type":"adaptive"}}`},
		{"anthropic.claude-sonnet-4-5-20250929-v1:0", ai.ThinkingMedium, nil,
			`{"anthropic_beta":["interleaved-thinking-2025-05-14"],"thinking":{"budget_tokens":8192,"display":"summarized","type":"enabled"}}`},
		{"anthropic.claude-sonnet-4-5-20250929-v1:0", ai.ThinkingHigh, nil,
			`{"anthropic_beta":["interleaved-thinking-2025-05-14"],"thinking":{"budget_tokens":14976,"display":"summarized","type":"enabled"}}`},
		{"anthropic.claude-sonnet-4-5-20250929-v1:0", ai.ThinkingOff, nil, `null`},
		{"anthropic.claude-sonnet-5-5", ai.ThinkingOff, ai.ThinkingLevelMap{ai.ThinkingOff: str("between_tools")}, `{"thinking":{"type":"between_tools"}}`},
		{"openai.gpt-oss-120b-1:0", ai.ThinkingHigh, nil, `{"reasoning_effort":"high"}`},
		{"openai.gpt-6.1-terra", ai.ThinkingMinimal, nil, `{"reasoning":{"effort":"low"}}`},
		{"moonshotai.kimi-k3", ai.ThinkingOff, efforts, `{"reasoning_effort":"none"}`},
		{"amazon.nova-pro-v1:0", ai.ThinkingHigh, nil, `null`},
	} {
		r := request{Model: ai.Model{ID: tt.id, Reasoning: true, ThinkingLevelMap: tt.of}, Options: ai.Options{Thinking: tt.level}}
		if got, _ := json.Marshal(bedrockThinking(r, claudeOnBedrock(r.Model))); string(got) != tt.want {
			t.Errorf("%s at %s: %s\nwant %s", tt.id, tt.level, got, tt.want)
		}
	}
	gov := request{Model: ai.Model{ID: "anthropic.claude-opus-5-6", BaseURL: BedrockURL("us-gov-west-1"), Reasoning: true}, Options: ai.Options{Thinking: ai.ThinkingHigh}}
	if got, _ := json.Marshal(bedrockThinking(gov, 56)); string(got) != `{"output_config":{"effort":"high"},"thinking":{"type":"adaptive"}}` {
		t.Errorf("GovCloud: %s", got)
	}
}

// Only the Claude models that take them get cache points.
func TestBedrockCachePoints(t *testing.T) {
	for id, want := range map[string]int{"anthropic.claude-opus-5-6": 2, "anthropic.claude-3-haiku-20240307-v1:0": 0, "amazon.nova-pro-v1:0": 0} {
		req, _ := bedrockRequest(request{Model: ai.Model{ID: id}, Context: ai.Context{SystemPrompt: "s", Messages: []ai.Message{ai.UserText("go")}}})
		n := 0
		for _, b := range slices.Concat(req.System, req.Messages[0].Content) {
			if b.CachePoint != nil {
				n++
			}
		}
		if n != want {
			t.Errorf("%s: %d cache points", id, n)
		}
	}
}

func TestBedrockUncached(t *testing.T) {
	testUncached(t, ai.Model{Provider: "bedrock", API: ai.APIBedrockConverseStream, BaseURL: BedrockURL("us-east-1"), ID: "anthropic.claude-opus-5-6"}, "cachePoint")
}
