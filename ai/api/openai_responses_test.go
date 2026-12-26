package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/api/apitest"
)

// OpenAI's newer models write their prompt cache by themselves and charge
// more for those tokens than for other input: both APIs count them apart.
func TestOpenAICacheWrites(t *testing.T) {
	const chatCall = `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"c1","type":"function",` +
		`"function":{"name":"ready","arguments":"{\"word\":\"ready\"}"}}]},"finish_reason":"tool_calls"}],` +
		`"usage":{"prompt_tokens":10000,"prompt_tokens_details":{"cached_tokens":8000,"cache_write_tokens":1900},"completion_tokens":50}}`
	const respCall = `{"status":"completed","output":[{"type":"function_call","call_id":"c1","name":"ready","arguments":"{\"word\":\"ready\"}"}],` +
		`"usage":{"input_tokens":10000,"input_tokens_details":{"cached_tokens":8000,"cache_write_tokens":1900,` +
		`"cache_write_tokens_details":{"ttl_30m_tokens":1900,"ttl_12h_tokens":0}},"output_tokens":50}}`
	f := newFakeOpenAI(t,
		func(map[string]any) (int, string) { return 200, chatCall },
		func(map[string]any) (int, string) { return 200, respCall })
	for _, path := range []string{"/chat/completions", "/responses"} {
		cfg := ai.Model{Provider: "openai-compatible", ID: "gpt", BaseURL: f.srv.URL}
		learned := ai.OpenLearned("")
		if path == "/responses" {
			learned.SetResponses(cfg)
		}
		res, used := ai.Check(context.Background(), testModels, cfg, "k", ai.Options{HTTPClient: f.srv.Client(), Learned: learned})
		if got := f.paths(); !res.OK || got[len(got)-1] != path {
			t.Fatalf("%s: %+v, requests %v", path, res, got)
		}
		if used != usageOf(100, 50, 8000, 1900) {
			t.Errorf("%s: usage %+v", path, used)
		}
	}
}

// firstPath is the path of the first request of a conversation with the
// model of cfg, and the session header it carried.
func firstPath(t *testing.T, cfg ai.Model) (path, session string) {
	t.Helper()
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		path, session = r.URL.Path, r.Header.Get("x-opencode-session")
		return apitest.Response(r, 200,
			`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],`+
				`"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`), nil
	})}
	c := newTestConv(cfg, "k", hc, "s", nil, nil)
	if _, err := c.send(context.Background(), nil, "hi"); err != nil {
		t.Fatalf("%+v: %v", cfg, err)
	}
	return path, session
}

func TestOpenAIOwnAPIUsesResponses(t *testing.T) {
	// A model on Chat Completions starts there, one on Responses there.
	for cfg, want := range map[ai.API]string{ai.APIOpenAICompletions: "/v1/chat/completions", ai.APIOpenAIResponses: "/v1/responses"} {
		if p, _ := firstPath(t, ai.Model{Provider: "openai", API: cfg, ID: "gpt-6.1-terra", BaseURL: "https://api.openai.com/v1"}); p != want {
			t.Fatalf("%s: %s", cfg, p)
		}
	}
	// OpenCode's services get their session header on Responses too.
	cfg := ai.Model{API: ai.APIOpenAICompletions, ID: "m", BaseURL: "https://opencode.ai/zen/v1"}
	learned := ai.OpenLearned("")
	learned.SetResponses(cfg)
	var session string
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		session = r.Header.Get("x-opencode-session")
		return apitest.Response(r, 200,
			`{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`), nil
	})}
	if _, err := newTestConv(cfg, "k", hc, "s", nil, learned).send(context.Background(), nil, "hi"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(session, "session-") {
		t.Errorf("session %q", session)
	}
}

func TestResponsesConversation(t *testing.T) {
	ctx := context.Background()
	turn := 0
	f := newFakeOpenAI(t, nil, func(map[string]any) (int, string) {
		turn++
		switch turn {
		case 1:
			return 200, respToolCall
		case 2:
			return 200, `{"status":"completed","output":[{"type":"reasoning","id":"rs_2","summary":[]},` +
				`{"type":"message","id":"msg_2","role":"assistant","status":"completed","content":[{"type":"output_text","text":"All ","annotations":[]},{"type":"output_text","text":"done.","annotations":[]}]}],` +
				`"usage":{"input_tokens":2000,"input_tokens_details":{"cached_tokens":1000},"output_tokens":5}}`
		case 3:
			return 200, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"I can't help with that."}]}],"usage":{"input_tokens":10,"output_tokens":5}}`
		}
		return 200, `{"status":"failed","error":{"code":"server_error","message":"boom"},"output":[]}`
	})
	tools := []ai.Tool{{Name: "phone_tap", Description: "Tap.", Parameters: map[string]any{"$schema": "x", "type": "object", "properties": map[string]any{"x": map[string]any{"type": "number"}}}}}
	r := responsesConv(ai.Model{API: ai.APIOpenAICompletions, ID: "gpt-6.1-terra", BaseURL: f.srv.URL + "/v1"}, f.srv.Client(), tools)
	r.attach(ai.ImageContent{Data: []byte{1, 2, 3}, MimeType: "image/png"})
	tr, err := r.send(ctx, nil, "Open Settings.")
	if err != nil {
		t.Fatal(err)
	}
	if calls := tr.ToolCalls(); len(calls) != 1 || calls[0].ID != "call_1" || calls[0].Name != "ready" || calls[0].Arguments["word"] != "ready" {
		t.Fatalf("calls %+v", calls)
	}
	if tr.Usage != usageOf(600, 50, 400, 0) {
		t.Errorf("usage %+v", tr.Usage)
	}
	req := f.last()
	if req.path != "/v1/responses" {
		t.Errorf("path %s", req.path)
	}
	if strings.Contains(req.raw, `"$schema"`) {
		t.Errorf("$schema sent: %s", req.raw)
	}
	in := req.body["input"].([]any)
	parts := in[0].(map[string]any)["content"].([]any)
	if len(parts) != 2 || parts[0].(map[string]any)["type"] != "input_image" ||
		parts[0].(map[string]any)["image_url"] != "data:image/png;base64,AQID" ||
		parts[1].(map[string]any)["type"] != "input_text" || parts[1].(map[string]any)["text"] != "Open Settings." {
		t.Errorf("first message: %v", parts)
	}

	// The call's result, with a screenshot: the model's items go back as
	// they came, without the call's id; then the output; then the
	// screenshot in a message of the person's.
	tr, err = r.send(ctx, []ai.Message{toolMsg("call_1", "tapped", ai.ImageContent{Data: []byte{9}})}, "")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Text() != "All done." || len(tr.ToolCalls()) != 0 || tr.Usage != usageOf(1000, 5, 1000, 0) {
		t.Errorf("turn %+v", tr)
	}
	in = f.last().body["input"].([]any)
	if len(in) != 5 {
		t.Fatalf("input %d items: %s", len(in), f.last().raw)
	}
	rs := in[1].(map[string]any)
	if rs["type"] != "reasoning" || rs["id"] != "rs_1" || rs["encrypted_content"] != "enc-1" {
		t.Errorf("reasoning: %v", rs)
	}
	fc := in[2].(map[string]any)
	if fc["type"] != "function_call" || fc["id"] != nil || fc["call_id"] != "call_1" || fc["name"] != "ready" || fc["arguments"] != `{"word":"ready"}` {
		t.Errorf("call: %v", fc)
	}
	out := in[3].(map[string]any)
	if out["type"] != "function_call_output" || out["call_id"] != "call_1" || out["output"] != "tapped" {
		t.Errorf("output: %v", out)
	}
	shot := in[4].(map[string]any)["content"].([]any)
	if in[4].(map[string]any)["role"] != "user" || shot[0].(map[string]any)["text"] != picturesLabel ||
		shot[1].(map[string]any)["image_url"] != "data:image/jpeg;base64,CQ==" {
		t.Errorf("screenshot: %v", in[4])
	}

	// The answer's message goes back without its id; the reasoning item
	// without encrypted content does not go back at all.
	if tr, err = r.send(ctx, nil, "Thanks."); err != nil || tr.StopReason != ai.StopReasonRefused {
		t.Fatalf("refusal: %+v %v", tr, err)
	}
	in = f.last().body["input"].([]any)
	if len(in) != 7 {
		t.Fatalf("input %d items: %s", len(in), f.last().raw)
	}
	msg := in[5].(map[string]any)
	if msg["type"] != "message" || msg["id"] != nil || msg["role"] != "assistant" {
		t.Errorf("message: %v", msg)
	}
	if strings.Contains(f.last().raw, "rs_2") {
		t.Error("a reasoning item without its content went back")
	}

	if _, err := r.send(ctx, nil, "Again."); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("failed response: %v", err)
	}
}

func TestResponsesErrorOutput(t *testing.T) {
	f := newFakeOpenAI(t, nil, func(map[string]any) (int, string) {
		return 200, `{"status":"completed","output":[{"type":"function_call","call_id":"c1","name":"phone_tap","arguments":"{\"x\":"}]}`
	})
	r := responsesConv(ai.Model{API: ai.APIOpenAICompletions, ID: "m", BaseURL: f.srv.URL}, f.srv.Client(), nil)
	tr, err := r.send(context.Background(), nil, "go")
	if err != nil || len(tr.ToolCalls()) != 1 || tr.ToolCalls()[0].ArgumentsError == "" {
		t.Fatalf("%+v %v", tr, err)
	}
	bad := toolMsg("c1", "bad arguments")
	bad.IsError = true
	if _, err := r.send(context.Background(), []ai.Message{bad}, ""); err != nil {
		t.Fatal(err)
	}
	in := f.last().body["input"].([]any)
	if o := in[len(in)-1].(map[string]any); o["output"] != "error: bad arguments" {
		t.Errorf("error result: %v", o)
	}
}

func TestChatFirstFallback(t *testing.T) {
	// A task's first turn: Chat Completions refuses the tools, Responses
	// gets the same conversation with the pictures the person shared, and
	// the conversation stays there.
	ctx := context.Background()
	f := newFakeOpenAI(t, refuseTools, respondCall)
	learned := ai.OpenLearned("")
	cfg := ai.Model{Provider: "openrouter", API: ai.APIOpenAICompletions, ID: "openai/gpt-6.1-terra", BaseURL: f.srv.URL}
	m := newTestConv(cfg, "k", f.srv.Client(), "sys", []ai.Tool{checkTool}, learned)
	m.attach(ai.ImageContent{Data: []byte{1}, MimeType: "image/png"})
	tr, err := m.send(ctx, nil, "First words.")
	if err != nil || len(tr.ToolCalls()) != 1 {
		t.Fatalf("turn %+v, err %v", tr, err)
	}
	// The refusal was about tools, not pictures: Chat Completions was not
	// asked again without them.
	if got := f.paths(); len(got) != 2 || got[0] != "/chat/completions" || got[1] != "/responses" {
		t.Fatalf("requests: %v", got)
	}
	parts := f.last().body["input"].([]any)[0].(map[string]any)["content"].([]any)
	if len(parts) != 2 || parts[0].(map[string]any)["type"] != "input_image" || parts[1].(map[string]any)["text"] != "First words." {
		t.Errorf("first turn: %v", parts)
	}
	if !learned.Responses(cfg) {
		t.Error("not remembered")
	}
	if _, err := m.send(ctx, []ai.Message{toolMsg("call_1", "ready")}, ""); err != nil {
		t.Fatal(err)
	}
	if got := f.paths(); len(got) != 3 || got[2] != "/responses" {
		t.Fatalf("requests: %v", got)
	}
	if _, err := newTestConv(cfg, "k", f.srv.Client(), "sys", nil, learned).send(ctx, nil, "Next."); err != nil {
		t.Fatal(err)
	}
	if got := f.paths(); len(got) != 4 || got[3] != "/responses" {
		t.Errorf("the next conversation starts on Chat Completions: %v", got)
	}

	// Responses fails once for a reason of its own; the person continues
	// the task, and Responses gets both their messages as they are.
	n := 0
	f = newFakeOpenAI(t, refuseTools, func(map[string]any) (int, string) {
		n++
		if n == 1 {
			return 400, `{"error":{"message":"Unsupported parameter: 'store'"}}`
		}
		return 200, respToolCall
	})
	cfg.BaseURL = f.srv.URL
	m = newTestConv(cfg, "k", f.srv.Client(), "sys", nil, ai.OpenLearned(""))
	if _, err := m.send(ctx, nil, "First words."); err == nil || !strings.Contains(err.Error(), "store") {
		t.Fatalf("err %v", err)
	}
	if _, err := m.send(ctx, nil, "More words."); err != nil {
		t.Fatal(err)
	}
	in := f.last().body["input"].([]any)
	if len(in) != 2 || in[0].(map[string]any)["content"] != "First words." || in[1].(map[string]any)["content"] != "More words." {
		t.Errorf("input: %v", in)
	}

	// A refusal for another reason stays on Chat Completions.
	f = newFakeOpenAI(t, func(map[string]any) (int, string) { return 400, `{"error":{"message":"bad request"}}` }, respondCall)
	cfg.BaseURL = f.srv.URL
	m = newTestConv(cfg, "k", f.srv.Client(), "sys", nil, ai.OpenLearned(""))
	if _, err := m.send(ctx, nil, "Hi."); err == nil {
		t.Fatal("no error")
	}
	if got := f.paths(); len(got) != 1 {
		t.Fatalf("requests: %v", got)
	}
}

// responsesConv is a conversation that starts on the Responses API.
func responsesConv(cfg ai.Model, hc *http.Client, tools []ai.Tool) *testConv {
	learned := ai.OpenLearned("")
	learned.SetResponses(cfg)
	return newTestConv(cfg, "k", hc, "sys", tools, learned)
}
