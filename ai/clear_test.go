package ai

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	custom = Model{API: APIAnthropicMessages, ID: "glm-5", BaseURL: "http://example.invalid"}
	chat   = Model{API: APIOpenAICompletions, ID: "m"}
)

// toolRuns are turns of an answer, one result of each size and the end of
// the send.
func toolRuns(sizes ...int) []Message {
	var msgs []Message
	for i, n := range sizes {
		msgs = append(msgs, AssistantMessage{}, ToolResult(strconv.Itoa(i), "", strings.Repeat("x", n), false), UserMessage{})
	}
	return msgs
}

// clearedAt are the indexes of the cleared messages.
func clearedAt(msgs []Message) (out []int) {
	for i, m := range msgs {
		switch m := m.(type) {
		case UserMessage:
			if m.Cleared {
				out = append(out, i)
			}
		case ToolResultMessage:
			if m.Cleared {
				out = append(out, i)
			}
		}
	}
	return out
}

// The old results go once the conversation is over KeepChars, not at it,
// and what goes stays gone.
func TestClearOld(t *testing.T) {
	for name, m := range map[string]Model{"messages": custom, "chat": chat} {
		t.Run(name, func(t *testing.T) {
			at := toolRuns(slices.Repeat([]int{KeepChars / 8}, 8)...)
			ClearOld(m, at, nil)
			if got := clearedAt(at); len(got) != 0 {
				t.Fatalf("at KeepChars: %v", got)
			}
			over := toolRuns(append(slices.Repeat([]int{KeepChars / 8}, 7), KeepChars/8+1)...)
			ClearOld(m, over, nil)
			want := []int{1, 4, 7}
			if got := clearedAt(over); !slices.Equal(got, want) {
				t.Fatalf("over KeepChars: %v", got)
			}
			over[22] = ToolResult("7", "", "short", false)
			ClearOld(m, over, nil)
			if got := clearedAt(over); !slices.Equal(got, want) {
				t.Fatalf("a mark was taken back: %v", got)
			}
			few := toolRuns(slices.Repeat([]int{KeepChars}, KeepResults-1)...)
			ClearOld(m, few, nil)
			if got := clearedAt(few); len(got) != 0 {
				t.Fatalf("fewer than KeepResults: %v", got)
			}
		})
	}
}

// The services that clear old results themselves are left alone.
func TestClearOldLeavesClaude(t *testing.T) {
	for _, id := range []string{"claude-opus-5-5", "anthropic/claude-opus-5.6", "global.anthropic.claude-opus-5-6"} {
		for _, url := range []string{"", custom.BaseURL} {
			msgs := toolRuns(slices.Repeat([]int{KeepChars}, 7)...)
			ClearOld(Model{API: APIAnthropicMessages, ID: id, BaseURL: url}, msgs, nil)
			if got := clearedAt(msgs); len(got) != 0 {
				t.Errorf("%s at %q: %v", id, url, got)
			}
		}
	}
	for _, m := range []Model{
		{API: APIBedrockConverseStream, ID: "global.anthropic.claude-opus-5-6-v1:0"},
		{API: APIBedrockConverseStream, ID: "arn:aws:bedrock:us-east-1:1:application-inference-profile/a", Name: "Claude Opus 5.6"},
	} {
		msgs := toolRuns(slices.Repeat([]int{KeepChars}, 7)...)
		ClearOld(m, msgs, nil)
		if got := clearedAt(msgs); len(got) != 0 {
			t.Errorf("%s: %v", m.ID, got)
		}
	}
	// A deployment with a name of its own, whose answers name the model.
	msgs := append(toolRuns(slices.Repeat([]int{KeepChars}, 7)...), AssistantMessage{Provider: "custom-1", Model: "prod", ResponseModel: "claude-opus-5-6"})
	ClearOld(Model{Provider: "custom-1", API: APIAnthropicMessages, ID: "prod", BaseURL: custom.BaseURL}, msgs, nil)
	if got := clearedAt(msgs); len(got) != 0 {
		t.Errorf("a deployment: %v", got)
	}
}

// Google's and Amazon's other models keep only the last results.
func TestClearOldElsewhere(t *testing.T) {
	for _, m := range []Model{
		{API: APIGoogleGenerativeAI, ID: "gemini-4-hydrogen"}, {API: APIGoogleVertex, ID: "gemini-4-hydrogen"},
		{API: APIBedrockConverseStream, ID: "amazon.nova-pro-v1:0"}, {API: APIAzureOpenAIResponses, ID: "gpt-6.1-terra"},
	} {
		msgs := toolRuns(slices.Repeat([]int{KeepChars}, 7)...)
		ClearOld(m, msgs, nil)
		if got := clearedAt(msgs); len(got) != 7-KeepResults {
			t.Errorf("%s: %v", m.API, got)
		}
	}
}

// Text beside the results is not a result: it stays.
func TestClearOldKeepsText(t *testing.T) {
	for _, m := range []Model{custom, chat} {
		msgs := toolRuns(slices.Repeat([]int{40_000}, 8)...)
		msgs[2] = UserText("a note")
		ClearOld(m, msgs, nil)
		if got := clearedAt(msgs); !slices.Equal(got, []int{1, 4, 7}) || msgs[2].(UserMessage).Text() != "a note" {
			t.Errorf("%s: cleared %v, the note is %+v", m.API, got, msgs[2])
		}
	}
}

// Pictures that no request sends again leave memory; their number stays. A
// turn whose results straddle the cut keeps the message with its pictures,
// which the cleared results of the turn still have.
func TestClearOldPictures(t *testing.T) {
	jpg := ImageContent{Data: []byte{0xff, 0xd8}, MimeType: "image/jpeg"}
	big := strings.Repeat("x", 40_000)
	var msgs []Message
	turn := func(results ...Message) {
		msgs = append(append(append(msgs, AssistantMessage{}), results...), UserMessage{})
	}
	turn(ToolResult("1", "", big, false, jpg))
	turn(ToolResult("2", "", big, false, jpg), ToolResult("2b", "", big, false))
	for _, id := range []string{"3", "4", "5", "6"} {
		turn(ToolResult(id, "", big, false, jpg))
	}
	ClearOld(chat, msgs, nil)
	if got := clearedAt(msgs); !slices.Equal(got, []int{1, 2, 4}) {
		t.Fatalf("cleared %v", got)
	}
	data := func(i int) []byte {
		images := msgs[i].(ToolResultMessage).Images()
		if len(images) != 1 || images[0].MimeType != jpg.MimeType {
			t.Fatalf("result %d has %+v", i, images)
		}
		return images[0].Data
	}
	if data(1) != nil || data(4) == nil || data(8) == nil {
		t.Errorf("pictures %v, %v, %v", data(1), data(4), data(8))
	}
}
