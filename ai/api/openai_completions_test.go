package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/api/apitest"
)

func TestOpenCodeSession(t *testing.T) {
	// OpenCode Go refuses a request without x-opencode-session, which must
	// stay the same through a task's conversation; other services get none.
	var got []string
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		got = append(got, r.Header.Get("x-opencode-session"))
		return apitest.Response(r, 200, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`), nil
	})}
	cfg := ai.Model{API: ai.APIOpenAICompletions, ID: "glm-5.3", BaseURL: "https://opencode.ai/inference/go/openai/v1"}
	o := newTestConv(cfg, "k", hc, "sys", nil, nil)
	for range 2 {
		if _, err := o.send(context.Background(), nil, "hi"); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 2 || got[0] == "" || got[0] != got[1] {
		t.Fatalf("sessions %q", got)
	}
	if o2 := newTestConv(cfg, "k", hc, "sys", nil, nil); o2.session == o.session {
		t.Fatal("two tasks share a session")
	}
	got = nil
	o = newTestConv(ai.Model{API: ai.APIOpenAICompletions, ID: "m", BaseURL: "https://api.example.com/v1"}, "k", hc, "sys", nil, nil)
	if _, err := o.send(context.Background(), nil, "hi"); err != nil || len(got) != 1 || got[0] != "" {
		t.Fatalf("err %v, sessions %q", err, got)
	}
}

func TestOpenAIExtraContent(t *testing.T) {
	// Gemini's OpenAI-compatible API signs each tool call and refuses the
	// next request when the call comes back without its signature (#105).
	const extra = `{"google":{"thought_signature":"c2ln"}}`
	var posts []string
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(r.Body)
		posts = append(posts, string(data))
		body := `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`
		if len(posts) == 1 {
			body = `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"c1","type":"function",` +
				`"function":{"name":"phone_apps","arguments":"{}"},"extra_content":` + extra + `}]},"finish_reason":"tool_calls"}]}`
		}
		return apitest.Response(r, 200, body), nil
	})}
	o := newTestConv(ai.Model{API: ai.APIOpenAICompletions, ID: "gemini", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai"}, "k", hc, "sys", nil, nil)
	tn, err := o.send(context.Background(), nil, "open the apps")
	if err != nil || len(tn.ToolCalls()) != 1 {
		t.Fatalf("first turn: %+v, %v", tn, err)
	}
	if _, err := o.send(context.Background(), []ai.Message{toolMsg("c1", "apps")}, ""); err != nil {
		t.Fatal(err)
	}
	if len(posts) != 2 || !strings.Contains(posts[1], `"extra_content":`+extra) {
		t.Fatalf("the second request lost the signature: %s", posts[len(posts)-1])
	}
	if strings.Contains(posts[0], "extra_content") {
		t.Fatalf("extra_content where no service sent one: %s", posts[0])
	}
}

func TestOpenAIImages(t *testing.T) {
	// A model of unknown inputs that takes no images: the request goes
	// again without them, which is learned, and later ones carry none.
	var posts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		posts = append(posts, string(data))
		if strings.Contains(string(data), "image_url") {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":{"message":"image input is not supported"}}`))
			return
		}
		apitest.Write(w, r, 200, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":1}}`)
	}))
	defer srv.Close()
	learned := ai.OpenLearned("")
	m := ai.Model{API: ai.APIOpenAICompletions, ID: "text-only", BaseURL: srv.URL}
	o := newTestConv(m, "k", srv.Client(), "sys", nil, learned)
	o.msgs = append(o.msgs, ai.AssistantMessage{Content: []ai.Content{ai.ToolCall{ID: "c1"}}, API: ai.APIOpenAICompletions})
	tr, err := o.send(context.Background(), []ai.Message{toolMsg("c1", "settled", ai.ImageContent{Data: []byte{1, 2, 3}, MimeType: "image/jpeg"})}, "")
	if err != nil || tr.Text() != "ok" || !learned.NoImages(m) || len(posts) != 2 || strings.Contains(posts[1], "image_url") {
		t.Fatalf("turn %+v, err %v, posts %d", tr, err, len(posts))
	}
	o.msgs = append(o.msgs, ai.AssistantMessage{Content: []ai.Content{ai.ToolCall{ID: "c2"}}, API: ai.APIOpenAICompletions})
	if _, err := o.send(context.Background(), []ai.Message{toolMsg("c2", "settled", ai.ImageContent{Data: []byte{1}})}, ""); err != nil || len(posts) != 3 {
		t.Fatalf("err %v, posts %d", err, len(posts))
	}

	// A model known to read pictures is never sent without them, nor
	// learned to read none: the refusal is the service's error.
	posts = nil
	m.ID, m.Input = "vision", []string{ai.InputText, ai.InputImage}
	o = newTestConv(m, "k", srv.Client(), "sys", nil, learned)
	o.msgs = append(o.msgs, ai.AssistantMessage{Content: []ai.Content{ai.ToolCall{ID: "c1"}}, API: ai.APIOpenAICompletions})
	if _, err := o.send(context.Background(), []ai.Message{toolMsg("c1", "settled", ai.ImageContent{Data: []byte{1}})}, ""); err == nil || len(posts) != 1 {
		t.Fatalf("err %v, posts %d", err, len(posts))
	}
	if learned.NoImages(m) {
		t.Error("a picture model was learned to read none")
	}

	// A conversation too long for the model is not about its pictures, even
	// when it fits without them: it goes once, and nothing is learned.
	posts = nil
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		posts = append(posts, string(data))
		if strings.Contains(string(data), "image_url") {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":{"message":"This model's maximum context length is 8192 tokens."}}`))
			return
		}
		apitest.Write(w, r, 200, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	})
	m.ID, m.Input = "short", nil
	o = newTestConv(m, "k", srv.Client(), "sys", nil, learned)
	o.msgs = append(o.msgs, ai.AssistantMessage{Content: []ai.Content{ai.ToolCall{ID: "c1"}}, API: ai.APIOpenAICompletions})
	if _, err := o.send(context.Background(), []ai.Message{toolMsg("c1", "settled", ai.ImageContent{Data: []byte{1}})}, ""); !errors.Is(err, ai.ErrOverflow) || len(posts) != 1 {
		t.Fatalf("err %v, posts %d", err, len(posts))
	}
	if learned.NoImages(m) {
		t.Error("an overflow taught that the model reads no pictures")
	}
}

func TestOpenAIRetries(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			w.Write([]byte(`{"error":{"message":"slow down"}}`))
			return
		}
		apitest.Write(w, r, 200, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	o := newTestConv(ai.Model{API: ai.APIOpenAICompletions, ID: "m", BaseURL: srv.URL}, "k", srv.Client(), "sys", nil, nil)
	if tr, err := o.send(context.Background(), nil, "hi"); err != nil || tr.Text() != "ok" || n != 2 {
		t.Fatalf("turn %+v, err %v, %d posts", tr, err, n)
	}
	o = newTestConv(ai.Model{API: ai.APIOpenAICompletions, ID: "m", BaseURL: srv.URL + "/missing"}, "k", srv.Client(), "sys", nil, nil)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		w.Write([]byte(`{"error":"no such model"}`))
	})
	if _, err := o.send(context.Background(), nil, "hi"); err == nil || err.Error() != "the API answered 404 Not Found: no such model" {
		t.Fatalf("err %v", err)
	}
}

// OpenAI-compatible APIs get the picture as an image_url part with the
// text; a model that takes none gets the text and a note.
func TestOpenAIAttach(t *testing.T) {
	var posts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		posts = append(posts, string(data))
		if strings.Contains(string(data), "image_url") {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":{"message":"image input is not supported"}}`))
			return
		}
		apitest.Write(w, r, 200, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":1}}`)
	}))
	defer srv.Close()
	o := newTestConv(ai.Model{API: ai.APIOpenAICompletions, ID: "text-only", BaseURL: srv.URL}, "k", srv.Client(), "sys", nil, nil)
	o.attach(ai.ImageContent{Data: []byte{1, 2}, MimeType: "image/png"})
	if _, err := o.send(context.Background(), nil, "The task"); err != nil {
		t.Fatal(err)
	}
	if len(posts) != 2 || !strings.Contains(posts[0], `"image_url":{"url":"data:image/png;base64,AQI="}`) || !strings.Contains(posts[0], "The task") {
		t.Fatalf("posts: %q", posts)
	}
	if strings.Contains(posts[1], "image_url") || !strings.Contains(posts[1], `The task\n[The pictures could not be sent`) {
		t.Fatalf("again: %s", posts[1])
	}
	if len(o.pending) != 0 {
		t.Fatal("pictures still pending")
	}
}

// Every turn sent back to a reasoning model of DeepSeek's, or of a service
// whose Compat asks for it, has reasoning_content, empty when it had none.
func TestReasoningContentSentBack(t *testing.T) {
	turn := ai.AssistantMessage{Content: ai.Contents{ai.TextContent{Text: "Opened."}}}
	yes, no := true, false
	for _, c := range []struct {
		m    ai.Model
		want bool
	}{
		{ai.Model{Provider: "deepseek", Reasoning: true}, true},
		{ai.Model{Provider: "relay", BaseURL: "https://api.DeepSeek.com/v1", Reasoning: true}, true},
		{ai.Model{Provider: "deepseek"}, false},
		{ai.Model{Provider: "deepseek", Reasoning: true, CompletionsCompat: &ai.OpenAICompletionsCompat{RequiresReasoningContentOnAssistantMessages: &no}}, false},
		{ai.Model{Provider: "kimi-cn", Reasoning: true, CompletionsCompat: &ai.OpenAICompletionsCompat{RequiresReasoningContentOnAssistantMessages: &yes}}, true},
		{ai.Model{Provider: "kimi-cn", Reasoning: true}, false},
	} {
		b, _ := ai.Marshal(chatAssistant(turn, c.m))
		if got := strings.Contains(string(b), `"reasoning_content":""`); got != c.want {
			t.Errorf("%+v: %s", c.m, b)
		}
	}
}

// Pictures for a model that reads none are a note that they could not be
// sent, wherever they are in the conversation.
func TestPicturesForAModelThatReadsNone(t *testing.T) {
	msgs := []ai.Message{
		ai.UserText("The task", png),
		ai.AssistantMessage{API: ai.APIOpenAICompletions},
		toolMsg("1", "settled", jpg), ai.UserMessage{},
		ai.AssistantMessage{API: ai.APIOpenAICompletions},
		toolMsg("2", "settled"), ai.UserText("Go on.", png),
	}
	m := ai.Model{API: ai.APIOpenAICompletions, ID: "text-only", Input: []string{ai.InputText}}
	sent, pictures := chatMessages(request{Model: m, Context: ai.Context{Messages: msgs}, noImages: !ai.ReadsImages(m, nil)})
	if pictures {
		t.Error("pictures for a model that reads none")
	}
	b, _ := json.Marshal(sent)
	for _, want := range []string{`"The task\n` + ai.NoImagesText + `"`, `"` + ai.NoImageText + `"`, `"Go on.\n` + ai.NoImagesText + `"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	if strings.Contains(string(b), "image_url") {
		t.Errorf("a picture: %s", b)
	}
}
