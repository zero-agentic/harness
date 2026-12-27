package providers

import "github.com/zero-agentic/harness/ai"

var google = Service{
	ID: "gemini", Name: "Google Gemini", API: ai.APIGoogleGenerativeAI, BaseURL: ai.GoogleURL,
	suggest: []string{"gemini-4-hydrogen", "gemini-helium", "gemini-4-neon", "gemini-4-carbon"},
	models:  googleModels,
}
