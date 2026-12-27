package api

import "testing"

func TestAzureURL(t *testing.T) {
	for version, want := range map[string]string{
		"":                   "https://res.openai.azure.com/openai/v1",
		"v1":                 "https://res.openai.azure.com/openai/v1",
		"preview":            "https://res.openai.azure.com/openai/v1?api-version=preview",
		"2025-04-01-preview": "https://res.openai.azure.com/openai?api-version=2025-04-01-preview",
	} {
		if got := AzureURL("res", version); got != want {
			t.Errorf("%q: %s", version, got)
		}
	}
}

func TestAzureAt(t *testing.T) {
	for base, want := range map[string]string{
		"https://res.openai.azure.com":                                                 "https://res.openai.azure.com/openai/v1/responses",
		"https://res.cognitiveservices.azure.com/":                                     "https://res.cognitiveservices.azure.com/openai/v1/responses",
		"https://res.services.ai.azure.com/openai":                                     "https://res.services.ai.azure.com/openai/v1/responses",
		"https://res.openai.azure.com/openai/v1/responses":                             "https://res.openai.azure.com/openai/v1/responses",
		"https://res.openai.azure.com/openai/v1?api-version=preview":                   "https://res.openai.azure.com/openai/v1/responses?api-version=preview",
		"https://res.openai.azure.com/openai?api-version=2025-04-01-preview":           "https://res.openai.azure.com/openai/responses?api-version=2025-04-01-preview",
		"https://gateway.example.com/azure":                                            "https://gateway.example.com/azure/responses",
		"https://res.openai.azure.com/openai/responses?api-version=2025-04-01-preview": "https://res.openai.azure.com/openai/responses?api-version=2025-04-01-preview",
	} {
		if got, err := azureAt(base, "/responses"); err != nil || got != want {
			t.Errorf("%s: %s, %v", base, got, err)
		}
	}
}
