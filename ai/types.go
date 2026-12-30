package ai

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
)

// API is the API a model is reached through.
type API string

const (
	APIAnthropicMessages     API = "anthropic-messages"
	APIOpenAICompletions     API = "openai-completions"
	APIOpenAIResponses       API = "openai-responses"
	APIAzureOpenAIResponses  API = "azure-openai-responses"
	APIGoogleGenerativeAI    API = "google-generative-ai"
	APIGoogleVertex          API = "google-vertex"
	APIBedrockConverseStream API = "bedrock-converse-stream"
	// APISystemOne is TypeSafe's: its models choose (Models.Choose) and
	// hold no conversation.
	APISystemOne API = "systemone"
)

// ThinkingLevel is how much a model thinks before it answers.
type ThinkingLevel string

const (
	ThinkingOff     ThinkingLevel = "off"
	ThinkingMinimal ThinkingLevel = "minimal"
	ThinkingLow     ThinkingLevel = "low"
	ThinkingMedium  ThinkingLevel = "medium"
	ThinkingHigh    ThinkingLevel = "high"
	ThinkingXHigh   ThinkingLevel = "xhigh"
	ThinkingMax     ThinkingLevel = "max"
)

// ThinkingLevels are the levels, from none to the most.
var ThinkingLevels = []ThinkingLevel{ThinkingOff, ThinkingMinimal, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax}

// ThinkingLevelMap is what a model's API is sent for each level. A level
// it does not have is the API's default (off through high; xhigh and max
// are offered only with a value); a nil value is a level not offered.
type ThinkingLevelMap map[ThinkingLevel]*string

// Context is the conversation a request sends: the system prompt, the
// messages so far and the tools the model may call. It stays with the
// caller, who adds the model's answer to it: a request is the same
// whatever happened before it, so the conversation can go on after a
// failure, be kept, and be sent again.
type Context struct {
	SystemPrompt string
	Messages     []Message
	Tools        []Tool
}

// Options are what a request needs besides the conversation.
type Options struct {
	// APIKey is the secret that says whose the request is, in the form the
	// service gives it out: an API key; for Vertex AI also the JSON of a
	// Google credentials file, a service account's or a person's; for
	// Bedrock also AWS access keys (api.AWSKeys).
	APIKey string
	// SessionID names the conversation to a service that asks for it
	// (x-opencode-session).
	SessionID string
	// HTTPClient sends the request; nil is http.DefaultClient.
	HTTPClient *http.Client
	// Learned is what the harness learned of the services; nil learns
	// nothing.
	Learned *Learned
	// Thinking is the conversation's thinking level, which each request
	// clamps to what its model offers (ClampThinkingLevel); empty is the
	// model's default, and sends nothing of it.
	Thinking ThinkingLevel
	// Uncached says no later request begins as this one does, so a service
	// that charges for keeping a prompt is not asked to.
	Uncached bool
}

// Client is o's HTTP client.
func (o Options) Client() *http.Client {
	if o.HTTPClient == nil {
		return http.DefaultClient
	}
	return o.HTTPClient
}

// NewSession is a random ID for one task's conversation, for
// Options.SessionID.
func NewSession() string {
	var b [16]byte
	rand.Read(b[:])
	return "session-" + hex.EncodeToString(b[:])
}
