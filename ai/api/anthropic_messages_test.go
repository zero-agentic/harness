package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/api/apitest"
)

func TestFallbacksOnlyWhereSupported(t *testing.T) {
	for model, want := range map[string]bool{"claude-opus-5-5": true, "claude-opus-5": true, "claude-fable-5-2": true,
		"claude-sonnet-5-5": true, "claude-fable-5-1": true, "claude-sonnet-5": false, "claude-haiku-5-5": false, "claude-opus-5-5-20261101": true,
		"claude-opus-5-6": true, "claude-sonnet-5-6": true} {
		var betas string
		hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			betas = r.Header.Get("Anthropic-Beta")
			return apitest.Response(r, 200, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`), nil
		})}
		c := newTestConv(ai.Model{Provider: "anthropic", API: ai.APIAnthropicMessages, ID: model, Cost: claudeCost}, "k", hc, "s", nil, nil)
		if _, err := c.send(context.Background(), nil, "hi"); err != nil {
			t.Fatal(err)
		}
		got := strings.Contains(betas, "server-side-fallback")
		if got != want {
			t.Errorf("%s: fallbacks %v, want %v", model, got, want)
		}
	}
}

// The service refuses a request whose input and longest answer are over
// the window together.
func TestLongestAnswerFitsTheWindow(t *testing.T) {
	const window = 32_000
	var asked struct {
		MaxTokens int `json:"max_tokens"`
	}
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil {
			t.Error(err)
		}
		return apitest.Response(r, 200, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`), nil
	})}
	c := newTestConv(ai.Model{Provider: "p", API: ai.APIAnthropicMessages, BaseURL: "https://p.example", ID: "m", ContextWindow: window}, "k", hc, "", nil, nil)
	const input = 24_000
	if _, err := c.send(context.Background(), nil, strings.Repeat("word", input)); err != nil {
		t.Fatal(err)
	}
	if asked.MaxTokens == 0 || input+asked.MaxTokens >= window {
		t.Errorf("max_tokens %d after an input of %d in a window of %d", asked.MaxTokens, input, window)
	}
}

func TestMessagesUncached(t *testing.T) {
	testUncached(t, ai.Model{Provider: "anthropic", API: ai.APIAnthropicMessages, ID: "claude-opus-5-6"}, "cache_control")
}
