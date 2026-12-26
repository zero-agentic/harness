package api

import (
	"testing"

	"github.com/zero-agentic/harness/ai"
)

// A conversation starts on the Responses API with a model on it, and on
// Chat Completions first with the others; then it keeps to the API of the
// model's last answer.
func TestRoute(t *testing.T) {
	chat := ai.Model{Provider: "custom-1a2b", API: ai.APIOpenAICompletions, ID: "gw-large"}
	resp := chat
	resp.API = ai.APIOpenAIResponses
	if a, b := route(chat, nil, nil), route(resp, nil, nil); a != "" || b != ai.APIOpenAIResponses {
		t.Fatalf("first: %q, %q", a, b)
	}
	answered := []ai.Message{ai.AssistantMessage{API: ai.APIOpenAICompletions, Provider: "custom-1a2b", Model: "gw-large"}}
	if a := route(resp, answered, nil); a != ai.APIOpenAICompletions {
		t.Fatalf("after an answer: %q", a)
	}
}
