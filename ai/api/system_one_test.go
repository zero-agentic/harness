package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/ai"
)

const chosenCalm = `{"model":"jev-1.16.0","answers":{"choice":{"type":"choice","choice":"calm","confidence":0.7,"probabilities":{"angry":0.2,"calm":0.8}}},"usage":{"input_tokens":120,"output_tokens":12}}`

var tone = ai.Choice{
	State:        map[string]string{"text": "Thanks & bye"},
	Instructions: "What is the tone?",
	Options:      []ai.ChoiceOption{{Name: "calm", Description: "A polite message"}, {Name: "angry"}},
}

// chooser is a System One server that answers with statuses in turn, the
// last one again and again, and a body; and the way to ask it.
func chooser(t *testing.T, body string, statuses ...int) (ask func(context.Context, ai.Choice) (ai.Chosen, error), sent *[]string) {
	t.Helper()
	sent = &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		status := statuses[min(len(*sent), len(statuses)-1)]
		*sent = append(*sent, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+strings.TrimSpace(string(b)))
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	ms := ai.CreateModels(ai.CreateProvider(ai.CreateProviderOptions{ID: "typesafe", Choices: SystemOne()}))
	m := ai.Model{Provider: "typesafe", API: ai.APISystemOne, ID: "jev-1.16.0", BaseURL: srv.URL + "/v1"}
	return func(ctx context.Context, c ai.Choice) (ai.Chosen, error) {
		return ms.Choose(ctx, m, c, ai.Options{APIKey: "k-secret", HTTPClient: srv.Client()})
	}, sent
}

// The options go in their order, which the answer depends on.
func TestSystemOneChoose(t *testing.T) {
	ask, sent := chooser(t, chosenCalm, 200)
	got, err := ask(t.Context(), tone)
	if err != nil || got.Name != "calm" || got.Confidence != 0.7 || got.Probabilities["angry"] != 0.2 || got.ResponseModel != "jev-1.16.0" ||
		got.Usage != (ai.Usage{Input: 120, Output: 12, TotalTokens: 132}) {
		t.Fatalf("%+v, %v", got, err)
	}
	const want = `POST /v1/systemone Bearer k-secret {"model":"jev-1.16.0","state":{"text":"Thanks & bye"},"questions":{"choice":{"type":"choice","instructions":"What is the tone?","criteria":{"calm":"A polite message","angry":null}}}}`
	if len(*sent) != 1 || (*sent)[0] != want {
		t.Errorf("sent %q", *sent)
	}
}

func TestSystemOneErrors(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		kind   ai.ErrorKind
	}{
		{401, `{"detail":{"error_type":"authentication_error","message":"Cannot authenticate k-secret."}}`, ai.ErrAuth},
		{400, `{"detail":{"error_type":"max_tokens_exceeded","message":"The request is longer than the limit."}}`, ai.ErrOverflow},
		{422, `{"detail":[{"loc":["body","state"],"msg":"Field required","type":"missing"}]}`, ai.ErrRejected},
		{200, `<html>hello</html>`, ai.ErrBadAnswer},
		{200, `{"answers":{}}`, ai.ErrBadAnswer},
		{200, strings.Replace(chosenCalm, `"choice":"calm"`, `"choice":"sad"`, 1), ai.ErrBadAnswer},
	} {
		ask, sent := chooser(t, c.body, c.status)
		_, err := ask(t.Context(), tone)
		if !errors.Is(err, c.kind) || strings.Contains(err.Error(), "k-secret") || len(*sent) != 1 {
			t.Errorf("%d %s: %v after %d requests", c.status, c.body, err, len(*sent))
		}
	}
	ask, sent := chooser(t, chosenCalm, 200)
	if _, err := ask(t.Context(), ai.Choice{Options: []ai.ChoiceOption{{Name: "a"}, {Name: "a"}}}); err == nil || len(*sent) != 0 {
		t.Errorf("two options of a name: %v, sent %q", err, *sent)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ask(ctx, tone); !errors.Is(err, context.Canceled) {
		t.Errorf("a done context: %v", err)
	}
	ms := ai.CreateModels(ai.CreateProvider(ai.CreateProviderOptions{ID: "typesafe", Choices: SystemOne()}))
	if _, err := ms.Choose(t.Context(), ai.Model{Provider: "typesafe", BaseURL: "http://127.0.0.1:1"}, tone, ai.Options{HTTPClient: &http.Client{Transport: noNetwork{}}}); !errors.Is(err, ai.ErrUnreachable) {
		t.Errorf("no network: %v", err)
	}
}

type noNetwork struct{}

func (noNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no network")
}

// 529 is TypeSafe's word for overloaded.
func TestSystemOneTriesAgain(t *testing.T) {
	t.Parallel()
	ask, sent := chooser(t, chosenCalm, 529, 200)
	if got, err := ask(t.Context(), tone); err != nil || got.Name != "calm" || len(*sent) != 2 {
		t.Errorf("%+v, %v after %d requests", got, err, len(*sent))
	}
}

// A model that only chooses is checked with a choice.
func TestCheckSystemOne(t *testing.T) {
	for body, problem := range map[string]string{strings.Replace(chosenCalm, `"choice":"calm"`, `"choice":"green"`, 1): "", `{"answers":{}}`: ai.CheckBadAnswer} {
		srv, reqs := checkServer(t, 200, body)
		ms := ai.CreateModels(ai.CreateProvider(ai.CreateProviderOptions{ID: "typesafe", Choices: SystemOne()}))
		r, used := ai.Check(t.Context(), ms, ai.Model{Provider: "typesafe", API: ai.APISystemOne, ID: "m", BaseURL: srv.URL}, "k", ai.Options{HTTPClient: srv.Client()})
		if r.Problem != problem || r.OK != (problem == "") || r.OK != (used.Input == 120) || len(*reqs) != 1 {
			t.Errorf("%s: %+v, %+v", body, r, used)
		}
	}
}
