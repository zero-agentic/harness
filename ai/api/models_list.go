package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// listWait bounds ListModels.
const listWait = 30 * time.Second

// ListModels asks the service of m which models it offers, by their IDs,
// sorted: GET /models on an OpenAI-compatible API and on System One, GET
// /v1/models on the Messages API. It says nothing of what each model can do. key may be
// empty for a service that needs none.
func ListModels(ctx context.Context, hc *http.Client, m ai.Model, key string) ([]string, error) {
	key = strings.TrimSpace(key)
	if hc == nil {
		hc = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	var url string
	var header http.Header
	if m.API != ai.APIAnthropicMessages {
		url, header = m.BaseURL+"/models", openAIHeader(key, "", m.BaseURL)
	} else {
		base := m.BaseURL
		if base == "" {
			base = ai.AnthropicURL
		}
		url, header = strings.TrimRight(base, "/")+"/v1/models?limit=1000", anHeader(key, ai.AnthropicOfficial(m), nil)
	}
	data, _, err := requestOnce(ctx, hc, http.MethodGet, url, header, nil)
	if err != nil {
		return nil, ai.Redact(err, key)
	}
	// The APIs answer {"data": [{"id": …}]}, Ollama's and LM Studio's
	// OpenAI-compatible servers too; System One {"models": [{"name": …}]}.
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("the API's answer is not JSON: %w", err)
	}
	ids := make([]string, 0, len(out.Data)+len(out.Models))
	for _, d := range out.Data {
		ids = append(ids, strings.TrimSpace(d.ID))
	}
	for _, d := range out.Models {
		ids = append(ids, strings.TrimSpace(d.Name))
	}
	slices.Sort(ids)
	return slices.DeleteFunc(slices.Compact(ids), func(id string) bool { return id == "" }), nil
}
