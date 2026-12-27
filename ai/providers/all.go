// Package providers is the catalog of the model services the harness knows:
// each service, the models it offers and what they cost.
package providers

import (
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/api"
)

// Service is a model service an app can offer: the API it speaks, its
// address, the models it suggests and the models the harness knows of it.
// Every address and API here was checked against the service's own
// documentation.
type Service struct {
	// ID names the service in settings and in usage. Its API key is saved
	// under it (KeyName), except for the custom entries.
	ID string
	// Name is the service's own name, in no language in particular.
	Name string
	// Region tells two entries of one service apart, empty when it has
	// one.
	Region string
	// API is ai.APISystemOne for a service whose models only choose and
	// cannot run an agent.
	API ai.API
	// BaseURL is the API's address; empty for the custom entries, whose
	// address the person types, and for Anthropic's own.
	BaseURL string
	// Models are the models to suggest, the default first.
	Models []ServiceModel
	// KeyOptional is a server on the person's own computer, which needs
	// no key unless they set one up.
	KeyOptional bool
	// Custom is an entry for an address the person types.
	Custom bool
	// Local is a server that usually runs on the person's computer.
	Local bool
	// PricedModels are the starts of the names of the models whose prices
	// the harness knows on this service.
	PricedModels []string

	suggest []string
	models  []ai.Model
}

// ServiceModel is a model a service suggests.
type ServiceModel struct {
	ID   string
	Name string // empty is ID
}

// Label is the model as the person reads it.
func (m ServiceModel) Label() string {
	if m.Name != "" {
		return m.Name
	}
	return m.ID
}

// The regions of Service.Region.
const (
	RegionChina  = "china"
	RegionGlobal = "global"
)

// services are the services Settings offers, in its order: Anthropic and
// OpenAI, the others by name, local servers, then the custom entries.
var services = []Service{
	anthropic,
	openai,
	deepseek,
	google,
	moonshotaiCN,
	moonshotai,
	openrouter,
	qwenCN,
	qwen,
	siliconflowCN,
	siliconflow,
	typesafe,
	volcengine,
	zaiCN,
	zai,
	ollama,
	lmstudio,
	rapidmlx,
	customOpenAI,
	customAnthropic,
}

// Services are the services Settings offers, in its order.
func Services() []Service {
	out := make([]Service, len(services))
	for i, s := range services {
		out[i] = filled(s)
	}
	return out
}

// ServiceByID is a service of Services.
func ServiceByID(id string) (Service, bool) {
	s, ok := lookup(id)
	if ok {
		s = filled(s)
	}
	return s, ok
}

func lookup(id string) (Service, bool) {
	for _, s := range services {
		if s.ID == id {
			return s, true
		}
	}
	return Service{}, false
}

// filled is s with its Models and PricedModels.
func filled(s Service) Service {
	cat := catalogOf(ai.Model{Provider: s.ID, API: s.API})
	s.Models = nil
	for _, id := range s.suggest {
		sm := ServiceModel{ID: id}
		if m, ok := exact(cat, id); ok {
			sm.Name = m.Name
		}
		s.Models = append(s.Models, sm)
	}
	s.PricedModels = pricedModels(cat)
	return s
}

// NewModels is a collection of the providers of Services, in its order.
func NewModels() *ai.Models {
	var ps []*ai.Provider
	for _, s := range services {
		base := s.BaseURL
		if s.API == ai.APIAnthropicMessages && !s.Custom {
			base = ai.AnthropicURL
		}
		var ms []ai.Model
		for _, m := range s.models {
			ms = append(ms, Normalize(ai.Model{Provider: s.ID, ID: m.ID}))
		}
		o := ai.CreateProviderOptions{ID: s.ID, Name: s.Name, BaseURL: base, Models: ms}
		if s.API == ai.APISystemOne {
			o.Choices = api.SystemOne()
		} else {
			o.API = streams(s.API)
		}
		ps = append(ps, ai.CreateProvider(o))
	}
	return ai.CreateModels(ps...)
}

// Custom is a provider the person added, which speaks a.
func Custom(id, name string, a ai.API) *ai.Provider {
	return ai.CreateProvider(ai.CreateProviderOptions{ID: id, Name: name, API: streams(a)})
}

// streams is the implementation of a; the OpenAI APIs have one, which picks
// between them for each request (api.OpenAI).
func streams(a ai.API) ai.ProviderStreams {
	switch a {
	case ai.APIAnthropicMessages:
		return api.AnthropicMessages()
	case ai.APIGoogleGenerativeAI:
		return api.GoogleGenerativeAI()
	case ai.APIGoogleVertex:
		return api.GoogleVertex()
	case ai.APIAzureOpenAIResponses:
		return api.AzureOpenAIResponses()
	case ai.APIBedrockConverseStream:
		return api.BedrockConverseStream()
	}
	return api.OpenAI()
}
