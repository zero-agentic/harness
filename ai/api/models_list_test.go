package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/ai"
)

// listAnswers are the lists of the services that write them in their own
// way, by path.
var listAnswers = map[string]string{
	"/one/models": `{"models":[{"name":"jev-preview"},{"name":"jev-latest"}]}`,
	"/v1beta/models": `{"models":[{"name":"models/gemini-4-hydrogen","supportedGenerationMethods":["generateContent","countTokens"]},` +
		`{"name":"models/gemini-embedding-2","supportedGenerationMethods":["embedContent"]}]}`,
	"/v1beta1/publishers/google/models": `{"publisherModels":[{"name":"publishers/google/models/imagen-5"},{"name":"publishers/google/models/gemini-4-hydrogen"}]}`,
	"/foundation-models": `{"modelSummaries":[` +
		`{"modelId":"amazon.nova-pro-v1:0","responseStreamingSupported":true,"inferenceTypesSupported":["ON_DEMAND"]},` +
		`{"modelId":"anthropic.claude-opus-5-6-v1:0","responseStreamingSupported":true,"inferenceTypesSupported":["INFERENCE_PROFILE"]}]}`,
	"/inference-profiles": `{"inferenceProfileSummaries":[{"inferenceProfileId":"global.anthropic.claude-opus-5-6-v1:0"}]}`,
}

// TestListModels lists a service's models over each API, with the key
// where each API takes it, and never says the key in an error.
func TestListModels(t *testing.T) {
	const key = "sk-list-secret"
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		if r.URL.Query().Get("fail") != "" || strings.HasSuffix(r.URL.Path, "/fail/models") {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"message":"bad key ` + key + `"}}`))
			return
		}
		if answer, ok := listAnswers[r.URL.Path]; ok {
			w.Write([]byte(answer))
			return
		}
		w.Write([]byte(`{"data":[{"id":"b-model"},{"id":"a-model"},{"id":"b-model"},{"id":" "}]}`))
	}))
	defer srv.Close()
	ctx := context.Background()

	ids, err := ListModels(ctx, srv.Client(), ai.Model{Provider: "gw", API: ai.APIOpenAICompletions, BaseURL: srv.URL + "/v1"}, key)
	if err != nil || !slices.Equal(ids, []string{"a-model", "b-model"}) || got.Method != http.MethodGet ||
		got.URL.Path != "/v1/models" || got.Header.Get("Authorization") != "Bearer "+key {
		t.Fatalf("OpenAI: %v %v %s %s %v", ids, err, got.Method, got.URL, got.Header)
	}
	ids, err = ListModels(ctx, srv.Client(), ai.Model{Provider: "gw", API: ai.APIAnthropicMessages, BaseURL: srv.URL}, key)
	if err != nil || len(ids) != 2 || got.URL.Path != "/v1/models" || got.Header.Get("X-Api-Key") != key || got.Header.Get("Anthropic-Version") == "" {
		t.Fatalf("Anthropic: %v %v %s %v", ids, err, got.URL, got.Header)
	}
	ids, err = ListModels(ctx, srv.Client(), ai.Model{Provider: "gw", API: ai.APISystemOne, BaseURL: srv.URL + "/one"}, key)
	if err != nil || !slices.Equal(ids, []string{"jev-latest", "jev-preview"}) || got.Header.Get("Authorization") != "Bearer "+key {
		t.Fatalf("System One: %v %v %v", ids, err, got.Header)
	}
	for _, c := range []struct {
		api        ai.API
		base       string
		want       []string
		at, header string
	}{
		{ai.APIGoogleGenerativeAI, "/v1beta", []string{"gemini-4-hydrogen"}, "/v1beta/models?pageSize=1000", "X-Goog-Api-Key"},
		{ai.APIGoogleVertex, "/v1/projects/p/locations/global", []string{"gemini-4-hydrogen"}, "/v1beta1/publishers/google/models?pageSize=1000", "X-Goog-Api-Key"},
		{ai.APIAzureOpenAIResponses, "/openai/v1?api-version=preview", []string{"a-model", "b-model"}, "/openai/v1/models?api-version=preview", "Api-Key"},
	} {
		ids, err := ListModels(ctx, srv.Client(), ai.Model{Provider: "gw", API: c.api, BaseURL: srv.URL + c.base}, key)
		if err != nil || !slices.Equal(ids, c.want) || got.URL.RequestURI() != c.at || got.Header.Get(c.header) != key {
			t.Errorf("%s: %v %v %s %v", c.api, ids, err, got.URL, got.Header)
		}
	}
	ids, err = ListModels(ctx, srv.Client(), ai.Model{Provider: "gw", API: ai.APIBedrockConverseStream, BaseURL: srv.URL}, key)
	if err != nil || !slices.Equal(ids, []string{"amazon.nova-pro-v1:0", "global.anthropic.claude-opus-5-6-v1:0"}) || got.Header.Get("Authorization") != "Bearer "+key {
		t.Errorf("Bedrock: %v %v %v", ids, err, got.Header)
	}
	_, err = ListModels(ctx, srv.Client(), ai.Model{Provider: "gw", API: ai.APIOpenAICompletions, BaseURL: srv.URL + "/fail"}, key)
	if err == nil || strings.Contains(err.Error(), key) {
		t.Fatalf("a refusal: %v", err)
	}
}
