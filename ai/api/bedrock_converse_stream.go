package api

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// Amazon Bedrock's ConverseStream (<base>/model/<id>/converse-stream), one
// request for the models of every vendor there. Its answer is AWS's event
// stream. What a vendor's model takes beyond it, its thinking, goes in
// additionalModelRequestFields, in the vendor's own words.
//
// Claude models get cache points after the system prompt, which covers the
// tools too, and after the last message; the others cache by themselves or
// not at all.

// BedrockURL is the address of Bedrock's models in an AWS region.
func BedrockURL(region string) string {
	host := "https://bedrock-runtime." + region + ".amazonaws.com"
	if strings.HasPrefix(region, "cn-") {
		host += ".cn"
	}
	return host
}

type (
	brRequest struct {
		System     []brBlock      `json:"system,omitempty"`
		Messages   []brMessage    `json:"messages"`
		ToolConfig *brTools       `json:"toolConfig,omitempty"`
		Inference  *brInference   `json:"inferenceConfig,omitempty"`
		Additional map[string]any `json:"additionalModelRequestFields,omitempty"`
	}
	brInference struct {
		MaxTokens int `json:"maxTokens"`
	}
	brMessage struct {
		Role    string    `json:"role"`
		Content []brBlock `json:"content"`
	}
	// brBlock is a block of a message, one of its fields.
	brBlock struct {
		Text       string       `json:"text,omitempty"`
		Image      *brImage     `json:"image,omitempty"`
		ToolUse    *brToolUse   `json:"toolUse,omitempty"`
		ToolResult *brResult    `json:"toolResult,omitempty"`
		Reasoning  *brReasoning `json:"reasoningContent,omitempty"`
		CachePoint *brCache     `json:"cachePoint,omitempty"`
	}
	brImage struct {
		Format string `json:"format"`
		Source struct {
			Bytes []byte `json:"bytes"`
		} `json:"source"`
	}
	brToolUse struct {
		ToolUseID string          `json:"toolUseId"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
	}
	brResult struct {
		ToolUseID string    `json:"toolUseId"`
		Content   []brBlock `json:"content"`
		Status    string    `json:"status"`
	}
	brReasoning struct {
		Text     *brReasoningText `json:"reasoningText,omitempty"`
		Redacted []byte           `json:"redactedContent,omitempty"`
	}
	brReasoningText struct {
		Text      string `json:"text"`
		Signature string `json:"signature,omitempty"`
	}
	brCache struct {
		Type string `json:"type"`
	}
	brTools struct {
		Tools []brTool `json:"tools"`
	}
	brTool struct {
		ToolSpec brToolSpec `json:"toolSpec"`
	}
	brToolSpec struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		InputSchema struct {
			JSON map[string]any `json:"json"`
		} `json:"inputSchema"`
	}
)

// emptyText stands for a text of nothing but spaces, which Bedrock refuses.
const emptyText = "<empty>"

var cachePoint = brBlock{CachePoint: &brCache{Type: "default"}}

// sendBedrock sends the conversation over ConverseStream and reads its
// answer.
func sendBedrock(ctx context.Context, r request, o *out) error {
	at := strings.TrimRight(r.Model.BaseURL, "/") + "/model/" + awsEscape(r.Model.ID) + "/converse-stream"
	rc, err := openWithoutPictures(r, func(r request) (io.ReadCloser, bool, error) {
		req, pictures := bedrockRequest(r)
		body, err := ai.Marshal(req)
		if err != nil {
			return nil, pictures, err
		}
		header, err := awsHeader(r.APIKey, http.MethodPost, at, body, time.Now())
		if err != nil {
			return nil, pictures, err
		}
		rc, err := openStream(ctx, r.client(), at, header, body, awsEventStream)
		return rc, pictures, err
	})
	if err != nil {
		return err
	}
	return read(o, rc, readBedrock)
}

// brEvent is the part of the events' payloads the harness reads; an
// event's type says which of it.
type brEvent struct {
	Index int `json:"contentBlockIndex"`
	Start struct {
		ToolUse *struct {
			ToolUseID string `json:"toolUseId"`
			Name      string `json:"name"`
		} `json:"toolUse"`
	} `json:"start"`
	Delta struct {
		Text    string `json:"text"`
		ToolUse struct {
			Input string `json:"input"`
		} `json:"toolUse"`
		Reasoning *struct {
			Text      string `json:"text"`
			Signature string `json:"signature"`
			Redacted  []byte `json:"redactedContent"`
		} `json:"reasoningContent"`
	} `json:"delta"`
	StopReason string `json:"stopReason"`
	Usage      struct {
		InputTokens           int64 `json:"inputTokens"`
		OutputTokens          int64 `json:"outputTokens"`
		CacheReadInputTokens  int64 `json:"cacheReadInputTokens"`
		CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
	} `json:"usage"`
	Message string `json:"message"`
}

// bedrockStatuses are the HTTP statuses of the exceptions of a stream.
var bedrockStatuses = map[string]int{
	"validationException": http.StatusBadRequest, "throttlingException": http.StatusTooManyRequests,
	"accessDeniedException": http.StatusForbidden,
}

// readBedrock reads the messages of ConverseStream into o. Only a call's
// block says that it starts; another starts with its first delta. The usage
// comes after the stop reason.
func readBedrock(body io.Reader, o *out) error {
	at := map[int]int{} // the API's index of an open block, to its index in o
	redacted := map[int][]byte{}
	stop := ""
	for m, err := range awsMessages(body) {
		if err == errAWSMessage {
			return &ai.APIError{Kind: ai.ErrBadAnswer, Message: err.Error()}
		}
		if err != nil {
			return err
		}
		if m.Type == "error" {
			return streamError(m.Error, m.Name)
		}
		var e brEvent
		if err := json.Unmarshal(m.Payload, &e); err != nil {
			return badJSON(err)
		}
		if m.Type == "exception" {
			return streamError(cmp.Or(e.Message, m.Name), strconv.Itoa(bedrockStatuses[m.Name]))
		}
		block := func(c ai.Content) (int, error) {
			if i, ok := at[e.Index]; ok {
				return i, nil
			}
			i, err := o.begin(c)
			at[e.Index] = i
			return i, err
		}
		var i int
		switch m.Name {
		case "contentBlockStart":
			if t := e.Start.ToolUse; t != nil {
				_, err = block(ai.ToolCall{ID: t.ToolUseID, Name: t.Name})
			}
		case "contentBlockDelta":
			switch t := e.Delta.Reasoning; {
			case t != nil && len(t.Redacted) > 0:
				if i, err = block(ai.ThinkingContent{Thinking: redactedThinking, Redacted: true}); err == nil {
					redacted[i] = append(redacted[i], t.Redacted...)
					sign(o, i, base64.StdEncoding.EncodeToString(redacted[i]))
				}
			case t != nil:
				if i, err = block(ai.ThinkingContent{}); err == nil {
					if t.Signature != "" {
						sign(o, i, o.msg.Content[i].(ai.ThinkingContent).ThinkingSignature+t.Signature)
					}
					err = o.delta(i, t.Text)
				}
			case e.Delta.ToolUse.Input != "":
				if i, ok := at[e.Index]; ok {
					err = o.delta(i, e.Delta.ToolUse.Input)
				}
			case e.Delta.Text != "":
				if i, err = block(ai.TextContent{}); err == nil {
					err = o.delta(i, e.Delta.Text)
				}
			}
		case "contentBlockStop":
			if i, ok := at[e.Index]; ok {
				delete(at, e.Index)
				err = o.end(i)
			}
		case "messageStop":
			stop = e.StopReason
		case "metadata":
			u := e.Usage
			o.msg.Usage = usageOf(u.InputTokens, u.OutputTokens, u.CacheReadInputTokens, u.CacheWriteInputTokens)
		}
		if err != nil {
			return err
		}
	}
	if stop == "" {
		return &ai.APIError{Kind: ai.ErrUnreachable, Message: "the API's answer ended before its stop reason"}
	}
	if err := o.endAll(); err != nil {
		return err
	}
	switch stop {
	case "guardrail_intervened", "content_filtered":
		o.clear()
		o.msg.StopReason = ai.StopReasonRefused
		return nil
	case "malformed_model_output", "malformed_tool_use":
		return &ai.APIError{Kind: ai.ErrServer, Message: "the model stopped: " + stop}
	}
	o.msg.StopReason, o.msg.ErrorMessage = mapStopReason(stop)
	if o.msg.StopReason == ai.StopReasonError {
		return &ai.APIError{Kind: ai.ErrOverflow, Message: o.msg.ErrorMessage}
	}
	return nil
}

// bedrockRequest is the request of the conversation of r; pictures says
// whether it carries any of this send's.
func bedrockRequest(r request) (req brRequest, pictures bool) {
	claude := claudeOnBedrock(r.Model)
	req.Messages, pictures = bedrockMessages(r, claude != 0)
	if r.SystemPrompt != "" {
		req.System = []brBlock{{Text: r.SystemPrompt}}
	}
	if len(r.Tools) > 0 {
		req.ToolConfig = &brTools{}
		for _, t := range r.Tools {
			spec := brToolSpec{Name: t.Name, Description: t.Description}
			spec.InputSchema.JSON = parameters(t.Parameters)
			req.ToolConfig.Tools = append(req.ToolConfig.Tools, brTool{spec})
		}
	}
	if claude >= claudeCaches {
		req.Inference = &brInference{MaxTokens: ai.AnswerRoom(r.Model, r.Context)}
	}
	if claude >= claudeCaches && !r.Uncached {
		if len(req.System) > 0 {
			req.System = append(req.System, cachePoint)
		}
		if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == "user" {
			req.Messages[n-1].Content = append(req.Messages[n-1].Content, cachePoint)
		}
	}
	req.Additional = bedrockThinking(r, claude)
	return req, pictures
}

// claudeName finds the family and version in the name of a Claude model,
// before 4 the version first: anthropic.claude-opus-4-6-v1,
// anthropic.claude-3-7-sonnet-20250219-v1:0.
var claudeName = regexp.MustCompile(`claude-(?:[a-z]+-)?(\d{1,2})(?:-(\d{1,2}))?(?:\D|$)`)

// The versions of Claude, as claudeOnBedrock has them, from which a model
// on Bedrock takes cache points and long answers, thinks adaptively, and
// takes block_binding.
const (
	claudeCaches  = 37
	claudeAdapts  = 46
	claudeUnbinds = 47
)

// claudeOnBedrock is the version of m, 46 for Claude 4.6, by its name or,
// for an inference profile of the person's, by the name they gave it; 0
// for a model that is no Claude, and 1 for a Claude that does not say.
func claudeOnBedrock(m ai.Model) int {
	name := strings.ToLower(m.ID + " " + m.Name)
	name = strings.NewReplacer(" ", "-", ".", "-", "_", "-", ":", "-").Replace(name)
	if !strings.Contains(name, "claude") {
		return 0
	}
	v := claudeName.FindStringSubmatch(name)
	if v == nil {
		return 1
	}
	major, _ := strconv.Atoi(v[1])
	minor, _ := strconv.Atoi(v[2])
	return major*10 + minor
}

// bedrockThinking are the fields that set the model's thinking at the
// conversation's level, nil for none.
func bedrockThinking(r request, claude int) map[string]any {
	level, ok := thinkingLevel(r)
	if !ok {
		return nil
	}
	if claude != 0 {
		return claudeThinking(r, claude, level)
	}
	id := strings.ToLower(r.Model.ID)
	switch {
	case !strings.Contains(id, "gpt-"):
		// Other vendors' efforts go through unchecked: only those the
		// model is known to take are sent.
		if v := r.Model.ThinkingLevelMap[level]; v != nil {
			return map[string]any{"reasoning_effort": *v}
		}
		return nil
	case level == ai.ThinkingOff:
		return nil
	case strings.Contains(id, "gpt-oss"):
		effort := anEffort(ai.Model{}, level) // low, medium or high
		return map[string]any{"reasoning_effort": effort}
	}
	v, _ := levelValue(r.Model, level)
	if level == ai.ThinkingMinimal {
		v = "low"
	}
	return map[string]any{"reasoning": map[string]any{"effort": v}}
}

// claudeThinking are the Messages API's fields of the thinking of a Claude
// model of a version, with summaries of it: adaptive at an effort, or
// before 4.6 within a budget of tokens. A turn's thinking belongs to the
// system prompt and tools it was written with: the models that take
// block_binding drop it when those change, where the API would refuse the
// request. AWS's GovCloud takes neither display nor block_binding.
func claudeThinking(r request, version int, level ai.ThinkingLevel) map[string]any {
	gov := strings.Contains(r.Model.BaseURL, ".us-gov-")
	thinking := map[string]any{}
	fields := map[string]any{"thinking": thinking}
	if !gov {
		thinking["display"] = "summarized"
	}
	switch {
	case version < claudeAdapts:
		if level == ai.ThinkingOff || version < claudeCaches {
			return nil
		}
		thinking["type"], thinking["budget_tokens"] = "enabled", min(claudeBudget(level), ai.AnswerRoom(r.Model, r.Context)-1024)
		fields["anthropic_beta"] = []string{"interleaved-thinking-2025-05-14"}
		return fields
	case level == ai.ThinkingOff:
		v, set, _ := offValue(r.Model)
		if !set {
			v = "disabled"
		}
		return map[string]any{"thinking": map[string]any{"type": v}}
	}
	thinking["type"] = "adaptive"
	fields["output_config"] = anOutput{Effort: anEffort(r.Model, level)}
	if version >= claudeUnbinds && !gov {
		thinking["block_binding"] = anBlockBinding{PrefixMismatchBehavior: "drop_block"}
		fields["anthropic_beta"] = []string{"thinking-binding-controls-2026-08-01"}
	}
	return fields
}

// claudeBudget is the budget of tokens of a level.
func claudeBudget(level ai.ThinkingLevel) int {
	switch level {
	case ai.ThinkingMinimal:
		return 1024
	case ai.ThinkingLow:
		return 2048
	case ai.ThinkingMedium:
		return 8192
	}
	return 16384
}

// bedrockMessages are the messages of a request. The person's and the
// model's turns alternate: the results of the calls and the person's texts
// that follow each other are one turn.
func bedrockMessages(r request, claude bool) (out []brMessage, pictures bool) {
	msgs := transformMessages(r.Messages, r.Model, ai.APIBedrockConverseStream)
	last := lastAssistant(msgs)
	add := func(role string, blocks ...brBlock) {
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, blocks...)
		} else if len(blocks) > 0 {
			out = append(out, brMessage{Role: role, Content: blocks})
		}
	}
	for i, msg := range msgs {
		switch m := msg.(type) {
		case ai.AssistantMessage:
			add("assistant", bedrockTurn(m, claude, strings.Contains(r.Model.ID, "kimi"))...)
		case ai.ToolResultMessage:
			text, images := resultSays(m, r.noImages)
			pictures = pictures || len(images) > 0 && i > last
			res := &brResult{ToolUseID: m.ToolCallID, Content: bedrockContent(text, images), Status: "success"}
			if len(res.Content) == 0 {
				res.Content = []brBlock{{Text: emptyText}}
			}
			if m.IsError {
				res.Status = "error"
			}
			add("user", brBlock{ToolResult: res})
		case ai.UserMessage:
			text, images := userSays(m, r.noImages)
			pictures = pictures || len(images) > 0 && i > last
			add("user", bedrockContent(text, images)...)
		}
	}
	return out, pictures
}

// bedrockTurn are the blocks of the model's turn as the request sends them
// back. Claude's thinking goes with its signature, or as text without one;
// Kimi's does not go back, nor does an empty one.
func bedrockTurn(m ai.AssistantMessage, claude, kimi bool) []brBlock {
	var out []brBlock
	for _, b := range m.Content {
		switch b := b.(type) {
		case ai.TextContent:
			if strings.TrimSpace(b.Text) != "" {
				out = append(out, brBlock{Text: b.Text})
			}
		case ai.ThinkingContent:
			switch {
			case kimi || strings.TrimSpace(b.Thinking) == "":
			case b.Redacted:
				if data, err := base64.StdEncoding.DecodeString(b.ThinkingSignature); err == nil && len(data) > 0 {
					out = append(out, brBlock{Reasoning: &brReasoning{Redacted: data}})
				}
			case claude && b.ThinkingSignature == "":
				out = append(out, brBlock{Text: b.Thinking})
			default:
				out = append(out, brBlock{Reasoning: &brReasoning{Text: &brReasoningText{Text: b.Thinking, Signature: b.ThinkingSignature}}})
			}
		case ai.ToolCall:
			out = append(out, brBlock{ToolUse: &brToolUse{ToolUseID: b.ID, Name: b.Name, Input: json.RawMessage(callArguments(b))}})
		}
	}
	return out
}

// bedrockContent are the blocks of pictures and a text.
func bedrockContent(text string, images []ai.ImageContent) []brBlock {
	var out []brBlock
	for _, im := range images {
		b := &brImage{Format: strings.TrimPrefix(cmp.Or(im.MimeType, "image/jpeg"), "image/")}
		if b.Format == "jpg" {
			b.Format = "jpeg"
		}
		b.Source.Bytes = im.Data
		out = append(out, brBlock{Image: b})
	}
	if strings.TrimSpace(text) != "" {
		out = append(out, brBlock{Text: text})
	}
	return out
}
