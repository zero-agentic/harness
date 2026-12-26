package api

import (
	"context"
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
