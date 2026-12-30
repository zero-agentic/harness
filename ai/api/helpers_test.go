package api

import (
	"context"
	"encoding/json"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/api/apitest"
)

// testModels are the providers the tests name, each on the APIs of its
// models.
var testModels = func() *ai.Models {
	var ps []*ai.Provider
	for _, id := range []string{"anthropic", "anthropic-compatible", "openai", "openai-compatible", "openrouter", "deepseek", "ollama", "custom-1"} {
		ps = append(ps, ai.CreateProvider(ai.CreateProviderOptions{ID: id, API: byAPI{}}))
	}
	return ai.CreateModels(ps...)
}()

// byAPI streams a model on its API.
type byAPI struct{}

func (byAPI) Stream(ctx context.Context, m ai.Model, c ai.Context, o ai.Options) iter.Seq[ai.AssistantMessageEvent] {
	s := OpenAI()
	switch m.API {
	case ai.APIAnthropicMessages:
		s = AnthropicMessages()
	case ai.APIGoogleGenerativeAI:
		s = GoogleGenerativeAI()
	case ai.APIGoogleVertex:
		s = GoogleVertex()
	case ai.APIAzureOpenAIResponses:
		s = AzureOpenAIResponses()
	case ai.APIBedrockConverseStream:
		s = BedrockConverseStream()
	}
	return s.Stream(ctx, m, c, o)
}

// testConv is a conversation for tests that sends the way the harness's
// loop does: it keeps the messages, clears the old ones before a request
// and takes the turn back.
type testConv struct {
	model   ai.Model
	key     string
	system  string
	tools   []ai.Tool
	msgs    []ai.Message
	session string
	// pending are pictures the person shared, for their next message with
	// words, before its text.
	pending []ai.ImageContent
	hc      *http.Client
	learned *ai.Learned
	// thinking is the conversation's level; medium unless a test says
	// otherwise.
	thinking ai.ThinkingLevel
}

func newTestConv(m ai.Model, key string, hc *http.Client, system string, tools []ai.Tool, learned *ai.Learned) *testConv {
	return &testConv{model: m, key: key, hc: hc, system: system, tools: tools, learned: learned, session: ai.NewSession(), thinking: ai.ThinkingMedium}
}

// send adds the results of the model's calls (ToolResultMessage), then the
// text, if any, as the person's message with the pictures waiting for it,
// sends the messages and adds the model's turn. A send after one that
// failed adds to the same conversation: the model never answered that
// turn.
func (c *testConv) send(ctx context.Context, results []ai.Message, text string) (ai.AssistantMessage, error) {
	c.msgs = append(c.msgs, results...)
	var images []ai.ImageContent
	if text != "" {
		images, c.pending = c.pending, nil
	}
	c.msgs = append(c.msgs, ai.UserText(text, images...))
	ai.ClearOld(c.model, c.msgs, c.learned)
	var (
		msg ai.AssistantMessage
		err error
	)
	for ev := range (byAPI{}).Stream(ctx, c.model, ai.Context{SystemPrompt: c.system, Tools: c.tools, Messages: c.msgs},
		ai.Options{APIKey: c.key, SessionID: c.session, HTTPClient: c.hc, Learned: c.learned, Thinking: c.thinking}) {
		switch ev := ev.(type) {
		case ai.DoneEvent:
			msg = ev.Message
		case ai.ErrorEvent:
			msg, err = ev.Error, ev.Err
		}
	}
	if err == nil && (len(msg.Content) > 0 || msg.StopReason != ai.StopReasonRefused) {
		c.msgs = append(c.msgs, msg)
	}
	return msg, err
}

// attach keeps pictures for the person's next message with words.
func (c *testConv) attach(images ...ai.ImageContent) { c.pending = append(c.pending, images...) }

// toolMsg is a tool message for a call.
func toolMsg(id, text string, images ...ai.ImageContent) ai.ToolResultMessage {
	return ai.ToolResult(id, "", text, false, images...)
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// issueMessage is what OpenAI's API answers on Chat Completions to a
// request with tools for gpt-6.1-terra (issue #121).
const issueMessage = "Function tools with reasoning effort are not supported for gpt-6.1-terra in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'."

// fakeOpenAI is an OpenAI-compatible API with Chat Completions and the
// Responses API, each answering with the function given, which sees the
// request's body.
type fakeOpenAI struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []fakeReq
}

type fakeReq struct {
	path   string
	header http.Header
	body   map[string]any
	raw    string
}

func newFakeOpenAI(t *testing.T, chat, resp func(body map[string]any) (int, string)) *fakeOpenAI {
	t.Helper()
	f := &fakeOpenAI{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(data, &body)
		f.mu.Lock()
		f.reqs = append(f.reqs, fakeReq{path: r.URL.Path, header: r.Header.Clone(), body: body, raw: string(data)})
		f.mu.Unlock()
		answer := chat
		if strings.HasSuffix(r.URL.Path, "/responses") {
			answer = resp
		}
		if answer == nil {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"message":"Invalid URL (POST ` + r.URL.Path + `)"}}`))
			return
		}
		status, out := answer(body)
		apitest.Write(w, r, status, out)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeOpenAI) paths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.reqs {
		out = append(out, r.path)
	}
	return out
}

func (f *fakeOpenAI) last() fakeReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

func refuseTools(map[string]any) (int, string) {
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": issueMessage, "type": "invalid_request_error"}})
	return 400, string(b)
}

const respToolCall = `{"id":"resp_1","status":"completed","output":[` +
	`{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"enc-1"},` +
	`{"type":"function_call","id":"fc_1","call_id":"call_1","name":"ready","arguments":"{\"word\":\"ready\"}","status":"completed"}],` +
	`"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":400},"output_tokens":50,"output_tokens_details":{"reasoning_tokens":30},"total_tokens":1050}}`

func respondCall(map[string]any) (int, string) { return 200, respToolCall }

// testUncached holds that a request to m asks for a cache, by the word mark
// in its body, unless it is Uncached.
func testUncached(t *testing.T, m ai.Model, mark string) {
	t.Helper()
	for _, uncached := range []bool{false, true} {
		var body []byte
		hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			body, _ = io.ReadAll(r.Body)
			return apitest.Response(r, 400, `{}`), nil
		})}
		c := ai.Context{SystemPrompt: "You help.", Messages: []ai.Message{ai.UserText("hi")},
			Tools: []ai.Tool{{Name: "tap", Parameters: map[string]any{"type": "object"}}}}
		for range (byAPI{}).Stream(t.Context(), m, c, ai.Options{APIKey: "k", HTTPClient: hc, Uncached: uncached}) {
		}
		if len(body) == 0 || strings.Contains(string(body), mark) == uncached {
			t.Errorf("uncached %v: %s", uncached, body)
		}
	}
}
