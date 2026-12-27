package api

import (
	"cmp"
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
// sorted: GET /models on an OpenAI-compatible API, on Azure (the models a
// resource may deploy, whatever its deployments are named), on System One
// and on the Gemini API, GET /v1/models on the Messages API, Google's
// Gemini models on Vertex AI, and on Bedrock the models that stream text on
// demand and AWS's inference profiles. It says nothing of what each model
// can do. key may be empty for a service that needs none.
func ListModels(ctx context.Context, hc *http.Client, m ai.Model, key string) ([]string, error) {
	key = strings.TrimSpace(key)
	if hc == nil {
		hc = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	list := listNamed
	if m.API == ai.APIBedrockConverseStream {
		list = listBedrock
	}
	ids, err := list(ctx, hc, m, key)
	if err != nil {
		return nil, ai.Redact(err, key)
	}
	slices.Sort(ids)
	return slices.DeleteFunc(slices.Compact(ids), func(id string) bool { return id == "" }), nil
}

// listNamed are the models of a service that lists them in one answer.
func listNamed(ctx context.Context, hc *http.Client, m ai.Model, key string) ([]string, error) {
	var at string
	var header http.Header
	var err error
	switch m.API {
	case ai.APIAnthropicMessages:
		at = strings.TrimRight(cmp.Or(m.BaseURL, ai.AnthropicURL), "/") + "/v1/models?limit=1000"
		header = anHeader(key, ai.AnthropicOfficial(m), nil)
	case ai.APIGoogleGenerativeAI:
		at, header = googleBase(m)+"/models?pageSize=1000", googleKeyHeader(key)
	case ai.APIGoogleVertex:
		at, header, err = vertexModels(ctx, hc, m, key)
	case ai.APIAzureOpenAIResponses:
		at, err = azureAt(m.BaseURL, "/models")
		header = azureHeader(key)
	default:
		at, header = m.BaseURL+"/models", openAIHeader(key, "", m.BaseURL)
	}
	if err != nil {
		return nil, err
	}
	data, _, err := requestOnce(ctx, hc, http.MethodGet, at, header, nil)
	if err != nil {
		return nil, err
	}
	// The APIs answer {"data": [{"id": …}]}, Ollama's and LM Studio's
	// OpenAI-compatible servers too; System One {"models": [{"name": …}]};
	// the Gemini API that too, with what each model is asked by; Vertex AI
	// {"publisherModels": [{"name": …}]}, Google's other models among them.
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			Name    string   `json:"name"`
			Methods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
		PublisherModels []struct {
			Name string `json:"name"`
		} `json:"publisherModels"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("the API's answer is not JSON: %w", err)
	}
	var ids []string
	for _, d := range out.Data {
		ids = append(ids, strings.TrimSpace(d.ID))
	}
	for _, d := range out.Models {
		if m.API != ai.APIGoogleGenerativeAI || slices.Contains(d.Methods, "generateContent") {
			ids = append(ids, strings.TrimPrefix(strings.TrimSpace(d.Name), "models/"))
		}
	}
	for _, d := range out.PublisherModels {
		if id := d.Name[strings.LastIndexByte(d.Name, '/')+1:]; strings.HasPrefix(id, "gemini") {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// listBedrock are the models of Bedrock in the region of m's address,
// which AWS lists at another host: those a request may name, and the
// inference profiles that stand for the ones it may not.
func listBedrock(ctx context.Context, hc *http.Client, m ai.Model, key string) ([]string, error) {
	base := strings.Replace(strings.TrimRight(m.BaseURL, "/"), "://bedrock-runtime", "://bedrock", 1)
	var out struct {
		ModelSummaries []struct {
			ModelID        string   `json:"modelId"`
			Streams        bool     `json:"responseStreamingSupported"`
			InferenceTypes []string `json:"inferenceTypesSupported"`
		} `json:"modelSummaries"`
		InferenceProfileSummaries []struct {
			InferenceProfileID string `json:"inferenceProfileId"`
		} `json:"inferenceProfileSummaries"`
	}
	for _, path := range []string{"/foundation-models?byOutputModality=TEXT", "/inference-profiles?maxResults=1000&type=SYSTEM_DEFINED"} {
		header, err := awsHeader(key, http.MethodGet, base+path, nil, time.Now())
		if err != nil {
			return nil, err
		}
		data, _, err := requestOnce(ctx, hc, http.MethodGet, base+path, header, nil)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, fmt.Errorf("the API's answer is not JSON: %w", err)
		}
	}
	var ids []string
	for _, s := range out.ModelSummaries {
		if s.Streams && slices.Contains(s.InferenceTypes, "ON_DEMAND") {
			ids = append(ids, s.ModelID)
		}
	}
	for _, s := range out.InferenceProfileSummaries {
		ids = append(ids, s.InferenceProfileID)
	}
	return ids, nil
}
