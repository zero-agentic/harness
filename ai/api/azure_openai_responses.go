package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/zero-agentic/harness/ai"
)

// Azure serves the Responses API at the address of a person's own
// resource, where a model is named by its deployment. Version v1 is in the
// path (/openai/v1); an earlier one, named by its date, is the query's
// api-version at /openai.

// azureHosts end the hosts of Azure's resources.
var azureHosts = []string{".openai.azure.com", ".cognitiveservices.azure.com", ".ai.azure.com"}

// AzureURL is the address of the Responses API of an Azure resource, by its
// name, at a version of the API: empty is v1.
func AzureURL(resource, version string) string {
	base := "https://" + url.PathEscape(resource) + azureHosts[0] + "/openai"
	switch version {
	case "", "v1":
		return base + "/v1"
	case "preview", "latest":
		return base + "/v1?api-version=" + version
	}
	return base + "?api-version=" + url.QueryEscape(version)
}

// azureAt is the URL of path under the address base, whose query it keeps.
// The address of a resource alone, or one copied with a path of the API, is
// that of its v1.
func azureAt(base, path string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/responses")
	for _, h := range azureHosts {
		if strings.HasSuffix(u.Hostname(), h) && (u.Path == "" || u.Path == "/openai" && !u.Query().Has("api-version")) {
			u.Path = "/openai/v1"
		}
	}
	u.Path += path
	return u.String(), nil
}

func azureHeader(key string) http.Header {
	h := http.Header{}
	if key != "" {
		h.Set("Api-Key", key)
	}
	return h
}

// sendAzureResponses sends the conversation over Azure's Responses API and
// reads its answer.
func sendAzureResponses(ctx context.Context, r request, o *out) error {
	at, err := azureAt(r.Model.BaseURL, "/responses")
	if err != nil {
		return err
	}
	return sendResponsesTo(ctx, responsesEndpoint{ai.APIAzureOpenAIResponses, at, azureHeader(r.APIKey)}, r, o)
}
