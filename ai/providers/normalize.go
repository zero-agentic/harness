package providers

import (
	"slices"
	"strings"

	"github.com/zero-agentic/harness/ai"
)

// Normalize is m with its defaults and what the catalog knows of it: the
// API and address of its service, its first suggested model when it names
// none, and the metadata of the catalog's model whose name is m's or the
// longest start of it (a dated name is its model). A name and a cost m has
// are kept.
// A provider the catalog does not know speaks m.API, Anthropic's when it
// is empty.
func Normalize(m ai.Model) ai.Model {
	m.Provider = strings.TrimSpace(m.Provider)
	m.ID = strings.TrimSpace(m.ID)
	m.BaseURL = strings.TrimRight(strings.TrimSpace(m.BaseURL), "/")
	if m.Provider == "" {
		m.Provider = Anthropic
	}
	if s, ok := lookup(m.Provider); ok {
		m.API = s.API
		if m.BaseURL == "" {
			m.BaseURL = s.BaseURL
		}
		if m.ID == "" && len(s.suggest) > 0 {
			m.ID = s.suggest[0]
		}
	} else if m.API == "" {
		m.API = ai.APIAnthropicMessages
	}
	if m.ID == "" && m.API == ai.APIAnthropicMessages {
		m.ID = DefaultModel
	}
	if openAIResponses(m) {
		m.API = ai.APIOpenAIResponses
	}
	cat, id := catalogOf(m), catalogID(m)
	if c, ok := exact(cat, id); ok && m.Name == "" {
		m.Name = c.Name
	}
	if c, ok := longest(cat, id); ok {
		m.Reasoning, m.ThinkingLevelMap, m.Input, m.ContextWindow, m.MaxTokens = c.Reasoning, c.ThinkingLevelMap, c.Input, c.ContextWindow, c.MaxTokens
		m.CompletionsCompat, m.MessagesCompat, m.ResponsesCompat = c.CompletionsCompat, c.MessagesCompat, c.ResponsesCompat
		switch m.API {
		case ai.APIAzureOpenAIResponses:
			// Azure is not known to take an effort within a conversation.
			m.ResponsesCompat = nil
		case ai.APIBedrockConverseStream:
			// AWS has prices of its own, by region.
			c.Cost = nil
		}
		if m.Cost == nil {
			m.Cost = c.Cost
		}
	}
	return m
}

// catalogOf are the models the catalog knows of m's provider: its
// service's, or, for a custom entry or another provider, those of the
// vendor whose API it speaks. Of Bedrock's it knows Claude's.
func catalogOf(m ai.Model) []ai.Model {
	if s, ok := lookup(m.Provider); ok && !s.Custom {
		return s.models
	}
	switch m.API {
	case ai.APIAnthropicMessages, ai.APIBedrockConverseStream:
		return anthropicModels
	case ai.APIGoogleGenerativeAI, ai.APIGoogleVertex:
		return googleModels
	case ai.APIAzureOpenAIResponses:
		return openaiModels
	}
	return nil
}

// catalogID is m's name as its vendor writes it: Bedrock puts the vendor
// before it, and the regions of an inference profile before that
// (global.anthropic.claude-opus-5-6).
func catalogID(m ai.Model) string {
	if m.API == ai.APIBedrockConverseStream {
		if _, id, ok := strings.Cut(m.ID, "anthropic."); ok {
			return id
		}
	}
	return m.ID
}

func exact(cat []ai.Model, id string) (ai.Model, bool) {
	for _, m := range cat {
		if m.ID == id {
			return m, true
		}
	}
	return ai.Model{}, false
}

// longest is the model of cat whose name is the longest start of id.
func longest(cat []ai.Model, id string) (ai.Model, bool) {
	best, ok := ai.Model{}, false
	for _, m := range cat {
		if strings.HasPrefix(id, m.ID) && len(m.ID) > len(best.ID) {
			best, ok = m, true
		}
	}
	return best, ok
}

// pricedModels are the names of the models of cat whose prices are known.
func pricedModels(cat []ai.Model) []string {
	var out []string
	for _, m := range cat {
		if m.Cost != nil {
			out = append(out, m.ID)
		}
	}
	slices.Sort(out)
	return out
}
