package api

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/zero-agentic/harness/ai"
)

// sendGoogleGenerativeAI sends the conversation over Google's own Gemini
// API and reads its answer.
func sendGoogleGenerativeAI(ctx context.Context, r request, o *out) error {
	at := googleBase(r.Model) + "/models/" + url.PathEscape(strings.TrimPrefix(r.Model.ID, "models/")) + ":streamGenerateContent?alt=sse"
	return sendGoogle(ctx, ai.APIGoogleGenerativeAI, at, googleKeyHeader(r.APIKey), r, o)
}

func googleBase(m ai.Model) string {
	return strings.TrimRight(cmp.Or(m.BaseURL, ai.GoogleURL), "/")
}

// googleKeyHeader is the header of a request with an API key of Google's.
func googleKeyHeader(key string) http.Header {
	h := http.Header{}
	if key != "" {
		h.Set("X-Goog-Api-Key", key)
	}
	return h
}
