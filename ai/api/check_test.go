package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/api/apitest"
)

// checkOf is Check, with the client that reaches the server, if any.
// What ai.Check asks.
const (
	checkSystem = "You are being checked before you work with tools. Call the ready tool once, with the word ready."
	checkText   = "Call the ready tool now."
)

var checkTool = ai.Tool{
	Name:        "ready",
	Description: "Say that you are ready.",
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"word": map[string]any{"type": "string", "description": "The word ready."},
		},
		"required": []string{"word"},
	},
}

func checkOf(ctx context.Context, m ai.Model, key string, hc *http.Client) ai.CheckResult {
	r, _ := ai.Check(ctx, testModels, m, key, ai.Options{HTTPClient: hc})
	return r
}

// checkServer is an OpenAI-compatible API that answers each request with
// status and body.
func checkServer(t *testing.T, status int, body string) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var reqs []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r)
		apitest.Write(w, r, status, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs
}

const (
	checkToolCall = `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"ready","arguments":"{\"word\":\"ready\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":300,"completion_tokens":10}}`
	checkSaid     = `{"choices":[{"message":{"role":"assistant","content":"Ready!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":300,"completion_tokens":3}}`
)

func TestCheck(t *testing.T) {
	ctx := context.Background()
	const key = "sk-check-secret"
	for _, c := range []struct {
		status  int
		body    string
		problem string
	}{
		{200, checkToolCall, ""},
		{200, checkSaid, ai.CheckNoTools},
		{401, `{"error":{"message":"bad key ` + key + `"}}`, ai.CheckBadKey},
		{403, `{"error":{"message":"forbidden"}}`, ai.CheckForbidden},
		{403, `{"error":{"message":"Country, region, or territory not supported"}}`, ai.CheckForbidden},
		{403, blockedPage, ai.CheckForbidden},
		{402, `{"error":{"message":"Insufficient Balance"}}`, ai.CheckNoCredit},
		{404, `{"error":{"message":"no such model"}}`, ai.CheckNotFound},
		{400, `{"error":{"message":"this model does not support tools"}}`, ai.CheckNoTools},
		{400, `{"error":{"message":"bad request"}}`, ai.CheckRejected},
		{200, `<html>hello</html>`, ai.CheckBadAnswer},
	} {
		srv, reqs := checkServer(t, c.status, c.body)
		r := checkOf(ctx, ai.Model{Provider: "openai-compatible", ID: "m", BaseURL: srv.URL}, key, srv.Client())
		if r.Problem != c.problem || r.OK != (c.problem == "") {
			t.Errorf("%d %s: %+v", c.status, c.body, r)
		}
		if strings.Contains(r.Detail, key) {
			t.Errorf("the key in the detail: %q", r.Detail)
		}
		if c.status >= 400 && r.Status != c.status {
			t.Errorf("status %d: %+v", c.status, r)
		}
		if len(*reqs) != 1 {
			t.Fatalf("%d requests", len(*reqs))
		}
		req := (*reqs)[0]
		if req.Header.Get("Authorization") != "Bearer "+key || req.URL.Path != "/chat/completions" {
			t.Errorf("request: %s %v", req.URL.Path, req.Header)
		}
	}

	// No answer at all.
	srv, _ := checkServer(t, 200, checkToolCall)
	url := srv.URL
	srv.Close()
	if r := checkOf(ctx, ai.Model{Provider: "openai-compatible", ID: "m", BaseURL: url}, key, nil); r.Problem != ai.CheckUnreachable {
		t.Errorf("closed server: %+v", r)
	}
	// Nothing to send without a model, and a server without a key gets
	// no Authorization at all.
	if r := checkOf(ctx, ai.Model{Provider: "openai-compatible", BaseURL: url}, key, nil); r.Problem != ai.CheckNoModel {
		t.Errorf("no model: %+v", r)
	}
	srv, reqs := checkServer(t, 200, checkToolCall)
	if r := checkOf(ctx, ai.Model{Provider: "ollama", ID: "qwen", BaseURL: srv.URL}, "", srv.Client()); !r.OK {
		t.Errorf("local: %+v", r)
	}
	if h := (*reqs)[0].Header; h.Get("Authorization") != "" || h.Get("X-Api-Key") != "" {
		t.Errorf("local server got %v", h)
	}
	for _, s := range []int{429, 500, 503} {
		if r := ai.ProblemOf(&ai.APIError{Kind: kindOf(s, "later"), Status: s, Message: "later"}); r.Problem != ai.CheckBusy {
			t.Errorf("%d: %+v", s, r)
		}
	}
}

// blockedPage is a firewall's answer in place of the API's, as
// Cloudflare's "Access denied" page: markup long before the title.
var blockedPage = "<!DOCTYPE html>\n<!--[if lt IE 7]> <html class=\"no-js ie6 oldie\" lang=\"en-US\"> <![endif]-->\n<head>\n" +
	strings.Repeat("<meta name=\"filler\" content=\"filler\" />\n", 12) +
	"<title>Access denied | api.example.com used Cloudflare to restrict access</title>\n</head>\n<body><h1>Error 1020</h1></body></html>"

func TestErrorMessagePage(t *testing.T) {
	const blocked = "Access denied | api.example.com used Cloudflare to restrict access"
	for _, c := range []struct{ body, want string }{
		{blockedPage, blocked},
		{"<html><head><TITLE lang=\"en\">\n  403 &amp; more\n</TITLE ></head></html>", "403 & more"},
		{"<html><body>no title</body></html>", "<html><body>no title</body></html>"},
		{"<html><title> </title></html>", "<html><title> </title></html>"},
		{"<html><titles>not a title</titles></html>", "<html><titles>not a title</titles></html>"},
		{"Forbidden <title>not a page</title>", "Forbidden <title>not a page</title>"},
		{`{"error":{"message":"<title>x</title>"}}`, "<title>x</title>"},
	} {
		if got := errorMessage([]byte(c.body)); got != c.want {
			t.Errorf("%q: %q, want %q", c.body, got, c.want)
		}
	}
	msg := errorMessage([]byte(blockedPage))
	if r := ai.ProblemOf(&ai.APIError{Kind: kindOf(403, msg), Status: 403, Message: msg}); r.Problem != ai.CheckForbidden || r.Detail != blocked {
		t.Errorf("blocked: %+v", r)
	}
}

func TestCheckErrorKinds(t *testing.T) {
	for _, c := range []struct {
		status  int
		message string
		problem string
	}{
		{400, issueMessage, ai.CheckToolsAPI},
		{404, "This model is only supported in v1/responses and not in v1/chat/completions.", ai.CheckToolsAPI},
		{400, "Function tools are not supported with reasoning for this model.", ai.CheckToolsAPI},
		{400, "this model does not support tools", ai.CheckNoTools},
		{400, "Function calling is not enabled for this model", ai.CheckNoTools},
		{400, "tools is unsupported", ai.CheckNoTools},
		// A request the service refused for its tools' shape is not a
		// model without tools.
		{400, "Invalid schema for function 'ready': 'word' is required", ai.CheckRejected},
		{400, "tool_choice must be one of none, auto", ai.CheckRejected},
		{400, "bad request", ai.CheckRejected},
		{401, "Use /v1/responses with a valid key", ai.CheckBadKey},
		{429, "Function tools: slow down", ai.CheckBusy},
		{404, "no such model", ai.CheckNotFound},
	} {
		r := ai.ProblemOf(&ai.APIError{Kind: kindOf(c.status, c.message), Status: c.status, Message: c.message})
		if r.Problem != c.problem || r.Status != c.status || r.Detail != c.message {
			t.Errorf("%d %q: %+v, want %s", c.status, c.message, r, c.problem)
		}
	}
	// A conversation too long for the model is no refusal of its tools,
	// and a rate limit of tokens is none of a conversation too long.
	for _, c := range []struct {
		status  int
		message string
		kind    ai.ErrorKind
	}{
		{400, "This model's maximum context length is 131072 tokens; reduce the tools or the messages.", ai.ErrOverflow},
		{413, "", ai.ErrOverflow},
		{400, "Rate limit: too many tokens", ai.ErrRejected},
		{429, "too many tokens per minute", ai.ErrRate},
	} {
		if k := kindOf(c.status, c.message); k != c.kind {
			t.Errorf("%d %q: %s, want %s", c.status, c.message, k, c.kind)
		}
	}
}

func TestCheckFallsBackToResponses(t *testing.T) {
	const key = "sk-fallback-test"
	f := newFakeOpenAI(t, refuseTools, respondCall)
	path := filepath.Join(t.TempDir(), "model-learned.json")
	learned := ai.OpenLearned(path)
	cfg := ai.Model{Provider: "openai-compatible", ID: "gpt-6.1-terra", BaseURL: f.srv.URL + "/v1"}
	res, used := ai.Check(context.Background(), testModels, cfg, key, ai.Options{HTTPClient: f.srv.Client(), Learned: learned})
	if !res.OK {
		t.Fatalf("check: %+v", res)
	}
	if got := f.paths(); len(got) != 2 || got[0] != "/v1/chat/completions" || got[1] != "/v1/responses" {
		t.Fatalf("requests: %v", got)
	}
	req := f.last()
	if req.header.Get("Authorization") != "Bearer "+key || strings.Contains(req.raw, key) {
		t.Errorf("the key: %v", req.header)
	}
	b := req.body
	if b["model"] != "gpt-6.1-terra" || b["instructions"] != checkSystem || b["tool_choice"] != "auto" || b["store"] != false {
		t.Errorf("body: %s", req.raw)
	}
	tools, _ := b["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools: %s", req.raw)
	}
	tl := tools[0].(map[string]any)
	if tl["type"] != "function" || tl["name"] != "ready" || tl["strict"] != false || tl["parameters"] == nil || tl["function"] != nil {
		t.Errorf("tool: %v", tl)
	}
	input, _ := b["input"].([]any)
	if len(input) != 1 || input[0].(map[string]any)["role"] != "user" || input[0].(map[string]any)["content"] != checkText {
		t.Errorf("input: %v", input)
	}
	// What it used: 1000 in, 400 of them from the cache, 50 out.
	if used != usageOf(600, 50, 400, 0) {
		t.Errorf("usage: %+v", used)
	}

	// Remembered, in the file too: the next check goes to Responses at
	// once, and so does a check that reads the file.
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `"model":"gpt-6.1-terra"`) {
		t.Fatalf("file: %s, %v", data, err)
	}
	apis2 := ai.OpenLearned(path)
	if res, _ := ai.Check(context.Background(), testModels, cfg, key, ai.Options{HTTPClient: f.srv.Client(), Learned: apis2}); !res.OK {
		t.Fatalf("second check: %+v", res)
	}
	if got := f.paths(); len(got) != 3 || got[2] != "/v1/responses" {
		t.Fatalf("requests: %v", got)
	}
	// Another model of the same service starts on Chat Completions.
	other := cfg
	other.ID = "other"
	if res, _ := ai.Check(context.Background(), testModels, other, key, ai.Options{HTTPClient: f.srv.Client(), Learned: apis2}); !res.OK {
		t.Fatalf("other model: %+v", res)
	}
	if got := f.paths(); len(got) != 5 || got[3] != "/v1/chat/completions" {
		t.Fatalf("requests: %v", got)
	}
}

func TestCheckNoResponsesAPI(t *testing.T) {
	// Chat Completions points at Responses, which the address lacks: the
	// person reads what Chat Completions said, never that the model
	// answered without a tool.
	f := newFakeOpenAI(t, refuseTools, nil)
	learned := ai.OpenLearned("")
	cfg := ai.Model{Provider: "openai-compatible", ID: "gpt-6.1-terra", BaseURL: f.srv.URL}
	res, _ := ai.Check(context.Background(), testModels, cfg, "k", ai.Options{HTTPClient: f.srv.Client(), Learned: learned})
	if res.OK || res.Problem != ai.CheckToolsAPI || res.Status != 400 || res.Detail != issueMessage {
		t.Fatalf("%+v", res)
	}
	if got := f.paths(); len(got) != 2 || got[1] != "/responses" {
		t.Fatalf("requests: %v", got)
	}
	if learned.Responses(cfg) {
		t.Error("remembered a Responses API that is not there")
	}

	// Responses refuses the request for a reason of its own: that is
	// what the person reads.
	f = newFakeOpenAI(t, refuseTools, func(map[string]any) (int, string) {
		return 400, `{"error":{"message":"Unsupported parameter: 'store'"}}`
	})
	res, _ = ai.Check(context.Background(), testModels, ai.Model{Provider: "openai-compatible", ID: "m", BaseURL: f.srv.URL}, "k", ai.Options{HTTPClient: f.srv.Client()})
	if res.Problem != ai.CheckRejected || res.Detail != "Unsupported parameter: 'store'" {
		t.Fatalf("%+v", res)
	}
}
