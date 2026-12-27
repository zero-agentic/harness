package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// chooseWait bounds a Choice, its retries included. An answer takes a
// fraction of a second.
const chooseWait = time.Minute

// SystemOne asks over TypeSafe's System One API.
func SystemOne() ai.ProviderChoices { return systemOne{} }

type systemOne struct{}

// s1Question names the one question of a request; the model does not read
// it.
const s1Question = "choice"

type s1Request struct {
	Model     string              `json:"model"`
	State     any                 `json:"state"`
	Questions map[string]s1Choice `json:"questions"`
}

type s1Choice struct {
	Type         string     `json:"type"`
	Instructions string     `json:"instructions,omitempty"`
	Criteria     s1Criteria `json:"criteria"`
}

// s1Criteria is an object of the options in their order, which the model's
// answer depends on.
type s1Criteria []ai.ChoiceOption

func (c s1Criteria) MarshalJSON() ([]byte, error) {
	b := []byte{'{'}
	for i, o := range c {
		if i > 0 {
			b = append(b, ',')
		}
		name, err := json.Marshal(o.Name)
		if err != nil {
			return nil, err
		}
		about := []byte("null")
		if o.Description != "" {
			if about, err = json.Marshal(o.Description); err != nil {
				return nil, err
			}
		}
		b = append(append(append(b, name...), ':'), about...)
	}
	return append(b, '}'), nil
}

func (systemOne) Choose(ctx context.Context, m ai.Model, c ai.Choice, o ai.Options) (ai.Chosen, error) {
	names := map[string]bool{}
	for _, x := range c.Options {
		if names[x.Name] {
			return ai.Chosen{}, fmt.Errorf("api: two options are named %q", x.Name)
		}
		names[x.Name] = true
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s1Request{Model: m.ID, State: c.State, Questions: map[string]s1Choice{
		s1Question: {Type: "choice", Instructions: c.Instructions, Criteria: c.Options},
	}}); err != nil {
		return ai.Chosen{}, err
	}
	wait, cancel := context.WithTimeout(ctx, chooseWait)
	defer cancel()
	base := strings.TrimRight(m.BaseURL, "/")
	data, err := retried(wait, func() ([]byte, bool, error) {
		return requestOnce(wait, o.Client(), http.MethodPost, base+"/systemone", openAIHeader(o.APIKey, "", base), body.Bytes())
	})
	if err != nil {
		if _, answered := errors.AsType[*ai.APIError](err); !answered && ctx.Err() == nil {
			err = unreachable(wait, err)
		}
		return ai.Chosen{}, err
	}
	return s1Chosen(data, names)
}

// s1Chosen reads the answer to a question whose options are names.
func s1Chosen(data []byte, names map[string]bool) (ai.Chosen, error) {
	var out struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Choice        string             `json:"choice"`
			Confidence    float64            `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Usage struct {
			Input  int64 `json:"input_tokens"`
			Output int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return ai.Chosen{}, &ai.APIError{Kind: ai.ErrBadAnswer, Message: "the API's answer is not JSON: " + err.Error()}
	}
	a := out.Answers[s1Question]
	if !names[a.Choice] {
		return ai.Chosen{}, &ai.APIError{Kind: ai.ErrBadAnswer, Message: fmt.Sprintf("the API chose %q, which is no option", a.Choice)}
	}
	return ai.Chosen{
		Name: a.Choice, Confidence: a.Confidence, Probabilities: a.Probabilities,
		ResponseModel: out.Model, Usage: usageOf(out.Usage.Input, out.Usage.Output, 0, 0),
	}, nil
}
