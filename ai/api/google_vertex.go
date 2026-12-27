package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/zero-agentic/harness/ai"
)

// VertexURL is the address of the Gemini API of a Google Cloud project at a
// location of Vertex AI: a region, "global", or "us" or "eu" for all of
// theirs. Without a project it is the address for an API key of Vertex AI,
// which names its project itself.
func VertexURL(project, location string) string {
	const global = "https://aiplatform.googleapis.com/v1"
	if project == "" {
		return global
	}
	base := global
	switch location {
	case "", "global":
		location = "global"
	case "us", "eu":
		base = "https://aiplatform." + location + ".rep.googleapis.com/v1"
	default:
		base = "https://" + location + "-aiplatform.googleapis.com/v1"
	}
	return base + "/projects/" + url.PathEscape(project) + "/locations/" + location
}

// sendGoogleVertex sends the conversation over the Gemini API of Vertex AI
// and reads its answer.
func sendGoogleVertex(ctx context.Context, tokens *googleTokens, r request, o *out) error {
	header, err := tokens.header(ctx, r.client(), r.APIKey)
	if err != nil {
		return err
	}
	at := strings.TrimRight(r.Model.BaseURL, "/") + "/publishers/google/models/" + url.PathEscape(r.Model.ID) + ":streamGenerateContent?alt=sse"
	return sendGoogle(ctx, ai.APIGoogleVertex, at, header, r, o)
}

// vertexModels is where Vertex AI lists Google's models, and the header of
// the request. The list is of no project and has no v1.
func vertexModels(ctx context.Context, hc *http.Client, m ai.Model, key string) (string, http.Header, error) {
	header, err := (&googleTokens{}).header(ctx, hc, key)
	if err != nil {
		return "", nil, err
	}
	u, err := url.Parse(m.BaseURL)
	if err != nil {
		return "", nil, err
	}
	u.Path, u.RawPath, u.RawQuery = "/v1beta1/publishers/google/models", "", "pageSize=1000"
	return u.String(), header, nil
}
