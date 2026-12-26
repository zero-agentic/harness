package providers

import "github.com/zero-agentic/harness/ai"

var google = Service{
	ID: "gemini", Name: "Google Gemini", API: ai.APIOpenAICompletions, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
	suggest: []string{"gemini-4-hydrogen", "gemini-helium", "gemini-4-neon", "gemini-4-carbon"},
	models:  googleModels,
}
