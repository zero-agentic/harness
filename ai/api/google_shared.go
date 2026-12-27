package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/zero-agentic/harness/ai"
)

// The Gemini API's streamGenerateContent, which Google serves itself
// (google_generative_ai.go) and on Vertex AI (google_vertex.go): the same
// request and answer at two addresses, each with its own way to say whose
// the request is.
//
// Gemini signs what it thought on the parts of its turn, text, thinking or
// call, and wants each signature back on the part it came on, an empty one
// too: without it the model loses its reasoning between calls.

type (
	gRequest struct {
		SystemInstruction *gContent  `json:"systemInstruction,omitempty"`
		Contents          []gContent `json:"contents"`
		Tools             []gTools   `json:"tools,omitempty"`
		GenerationConfig  *gConfig   `json:"generationConfig,omitempty"`
	}
	gContent struct {
		Role  string  `json:"role,omitempty"`
		Parts []gPart `json:"parts"`
	}
	gPart struct {
		Text             *string    `json:"text,omitempty"`
		Thought          bool       `json:"thought,omitempty"`
		InlineData       *gBlob     `json:"inlineData,omitempty"`
		FunctionCall     *gCall     `json:"functionCall,omitempty"`
		FunctionResponse *gResponse `json:"functionResponse,omitempty"`
		ThoughtSignature string     `json:"thoughtSignature,omitempty"`
	}
	gBlob struct {
		MimeType string `json:"mimeType"`
		Data     []byte `json:"data"`
	}
	gCall struct {
		ID   string          `json:"id,omitempty"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args,omitempty"`
	}
	gResponse struct {
		ID       string            `json:"id,omitempty"`
		Name     string            `json:"name"`
		Response map[string]string `json:"response"`
		Parts    []gPart           `json:"parts,omitempty"`
	}
	gTools struct {
		FunctionDeclarations []gFunction `json:"functionDeclarations"`
	}
	gFunction struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Parameters  any    `json:"parametersJsonSchema"`
	}
	gConfig struct {
		ThinkingConfig *gThinking `json:"thinkingConfig,omitempty"`
	}
	gThinking struct {
		IncludeThoughts bool   `json:"includeThoughts,omitempty"`
		ThinkingLevel   string `json:"thinkingLevel,omitempty"`
		ThinkingBudget  *int   `json:"thinkingBudget,omitempty"`
	}
)

func gText(s string) gPart { return gPart{Text: &s} }

// gEvent is the part of an event of the stream the harness reads.
type gEvent struct {
	Candidates []struct {
		Content      gContent `json:"content"`
		FinishReason string   `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	UsageMetadata *struct {
		PromptTokenCount        int64 `json:"promptTokenCount"`
		ToolUsePromptTokenCount int64 `json:"toolUsePromptTokenCount"`
		CachedContentTokenCount int64 `json:"cachedContentTokenCount"`
		CandidatesTokenCount    int64 `json:"candidatesTokenCount"`
		ThoughtsTokenCount      int64 `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
	ModelVersion string `json:"modelVersion"`
	Error        *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// sendGoogle sends the conversation over api to url with header and reads
// its answer.
func sendGoogle(ctx context.Context, api ai.API, url string, header http.Header, r request, o *out) error {
	rc, err := openWithoutPictures(r, func(r request) (io.ReadCloser, bool, error) {
		req, pictures := googleRequest(r, api)
		body, err := ai.Marshal(req)
		if err != nil {
			return nil, pictures, err
		}
		rc, err := openStream(ctx, r.client(), url, header, body, serverSentEvents)
		return rc, pictures, err
	})
	if err != nil {
		return err
	}
	return read(o, rc, readGoogle)
}

// readGoogle reads the events of the Gemini API into o. A part that goes on
// with the text or the thinking before it is a delta of its block; a call
// comes whole. A refused prompt or answer leaves no blocks.
func readGoogle(body io.Reader, o *out) error {
	at := -1 // the block of text or thinking still open
	thinking := false
	calls := map[string]bool{}
	var finish, blocked string
	for ev, err := range SSE(body) {
		if err != nil {
			return err
		}
		if noData(ev) {
			continue
		}
		var e gEvent
		if err := json.Unmarshal([]byte(ev.Data), &e); err != nil {
			return badJSON(err)
		}
		if e.Error != nil {
			return streamError(e.Error.Message, strconv.Itoa(e.Error.Code))
		}
		if e.ModelVersion != "" && e.ModelVersion != o.msg.Model {
			o.msg.ResponseModel = e.ModelVersion
		}
		if u := e.UsageMetadata; u != nil {
			o.msg.Usage = usageOf(max(0, u.PromptTokenCount+u.ToolUsePromptTokenCount-u.CachedContentTokenCount),
				u.CandidatesTokenCount+u.ThoughtsTokenCount, u.CachedContentTokenCount, 0)
		}
		blocked = cmp.Or(blocked, e.PromptFeedback.BlockReason)
		if len(e.Candidates) == 0 {
			continue
		}
		finish = cmp.Or(e.Candidates[0].FinishReason, finish)
		for _, p := range e.Candidates[0].Content.Parts {
			if p.FunctionCall != nil {
				if err := o.end(at); err != nil {
					return err
				}
				at = -1
				if err := googleCall(o, p, calls); err != nil {
					return err
				}
				continue
			}
			if p.Text == nil || *p.Text == "" && p.ThoughtSignature == "" {
				continue
			}
			if at < 0 || thinking != p.Thought {
				if err := o.end(at); err != nil {
					return err
				}
				var c ai.Content = ai.TextContent{}
				if p.Thought {
					c = ai.ThinkingContent{}
				}
				if at, err = o.begin(c); err != nil {
					return err
				}
				thinking = p.Thought
			}
			if err := o.delta(at, *p.Text); err != nil {
				return err
			}
			if p.ThoughtSignature != "" {
				sign(o, at, p.ThoughtSignature)
			}
		}
	}
	if finish == "" && blocked == "" {
		return &ai.APIError{Kind: ai.ErrUnreachable, Message: "the API's answer ended before its finish reason"}
	}
	if err := o.endAll(); err != nil {
		return err
	}
	if finish == "" || googleRefusals[finish] {
		o.clear()
		o.msg.StopReason = ai.StopReasonRefused
		return nil
	}
	switch finish {
	case "STOP":
		o.msg.StopReason = ai.StopReasonStop
		if o.hasCalls() {
			o.msg.StopReason = ai.StopReasonToolUse
		}
	case "MAX_TOKENS", "CONTINUATION":
		o.msg.StopReason = ai.StopReasonLength
	default:
		return &ai.APIError{Kind: ai.ErrServer, Message: "the model stopped: " + finish}
	}
	return nil
}

// googleRefusals are the finish reasons of an answer the service would not
// give.
var googleRefusals = map[string]bool{
	"SAFETY": true, "PROHIBITED_CONTENT": true, "BLOCKLIST": true, "SPII": true, "RECITATION": true, "MODEL_ARMOR": true,
}

// googleCall adds the call of part p to o. Gemini before 3 names no calls,
// and a name seen before is another call's: such a call gets an id of the
// harness's, for its result to follow.
func googleCall(o *out, p gPart, seen map[string]bool) error {
	id := p.FunctionCall.ID
	if id == "" || seen[id] {
		var b [8]byte
		rand.Read(b[:])
		id = "call_" + hex.EncodeToString(b[:])
	}
	seen[id] = true
	i, err := o.begin(ai.ToolCall{ID: id, Name: p.FunctionCall.Name, ThoughtSignature: p.ThoughtSignature})
	if err != nil {
		return err
	}
	if err := o.delta(i, string(p.FunctionCall.Args)); err != nil {
		return err
	}
	return o.end(i)
}

// sign keeps signature on the block i of text or thinking.
func sign(o *out, i int, signature string) {
	switch c := o.msg.Content[i].(type) {
	case ai.TextContent:
		c.TextSignature = signature
		o.msg.Content[i] = c
	case ai.ThinkingContent:
		c.ThinkingSignature = signature
		o.msg.Content[i] = c
	}
}

// googleRequest is the request of the conversation of r over api; pictures
// says whether it carries any of this send's.
func googleRequest(r request, api ai.API) (req gRequest, pictures bool) {
	req.Contents, pictures = googleContents(r, api)
	if r.SystemPrompt != "" {
		req.SystemInstruction = &gContent{Parts: []gPart{gText(r.SystemPrompt)}}
	}
	if len(r.Tools) > 0 {
		var fs []gFunction
		for _, t := range r.Tools {
			fs = append(fs, gFunction{Name: t.Name, Description: t.Description, Parameters: constAsEnum(parameters(t.Parameters), false)})
		}
		req.Tools = []gTools{{FunctionDeclarations: fs}}
	}
	if t := googleThinking(r); t != nil {
		req.GenerationConfig = &gConfig{ThinkingConfig: t}
	}
	return req, pictures
}

// googleContents are the messages of a request over api. The results of a
// turn's calls are one turn of the person's, each named by its call.
// Gemini reads a result's pictures within it since 3; before, they follow
// the results.
func googleContents(r request, api ai.API) (out []gContent, pictures bool) {
	msgs := transformMessages(r.Messages, r.Model, api)
	last := lastAssistant(msgs)
	before3 := geminiBefore3(r.Model.ID)
	names := map[string]string{}
	var results, after []gPart
	flush := func() {
		if len(results) > 0 {
			out = append(out, gContent{Role: "user", Parts: results})
		}
		if len(after) > 0 {
			out = append(out, gContent{Role: "user", Parts: append([]gPart{gText(picturesLabel)}, after...)})
		}
		results, after = nil, nil
	}
	for i, msg := range msgs {
		switch m := msg.(type) {
		case ai.AssistantMessage:
			flush()
			for _, c := range m.ToolCalls() {
				names[c.ID] = c.Name
			}
			if parts := googleTurn(m, before3); len(parts) > 0 {
				out = append(out, gContent{Role: "model", Parts: parts})
			}
		case ai.ToolResultMessage:
			text, images := resultSays(m, r.noImages)
			pictures = pictures || len(images) > 0 && i > last
			res := &gResponse{Name: cmp.Or(names[m.ToolCallID], m.ToolName), Response: map[string]string{"output": text}}
			if m.IsError {
				res.Response = map[string]string{"error": text}
			}
			if before3 {
				after = append(after, googleImages(images)...)
			} else {
				res.ID, res.Parts = m.ToolCallID, googleImages(images)
			}
			results = append(results, gPart{FunctionResponse: res})
		case ai.UserMessage:
			flush()
			text, images := userSays(m, r.noImages)
			pictures = pictures || len(images) > 0 && i > last
			parts := googleImages(images)
			if text != "" {
				parts = append(parts, gText(text))
			}
			if len(parts) > 0 {
				out = append(out, gContent{Role: "user", Parts: parts})
			}
		}
	}
	flush()
	return out, pictures
}

// googleTurn are the parts of the model's turn as the request sends them
// back; an empty part goes only for its signature.
func googleTurn(m ai.AssistantMessage, before3 bool) []gPart {
	var out []gPart
	add := func(p gPart, signature string) {
		p.ThoughtSignature = signature
		if p.FunctionCall != nil || signature != "" || strings.TrimSpace(*p.Text) != "" {
			out = append(out, p)
		}
	}
	for _, b := range m.Content {
		switch b := b.(type) {
		case ai.TextContent:
			add(gText(b.Text), b.TextSignature)
		case ai.ThinkingContent:
			p := gText(b.Thinking)
			p.Thought = true
			add(p, b.ThinkingSignature)
		case ai.ToolCall:
			c := &gCall{ID: b.ID, Name: b.Name, Args: json.RawMessage(callArguments(b))}
			if before3 {
				c.ID = ""
			}
			add(gPart{FunctionCall: c}, b.ThoughtSignature)
		}
	}
	return out
}

func googleImages(images []ai.ImageContent) []gPart {
	var out []gPart
	for _, im := range images {
		out = append(out, gPart{InlineData: &gBlob{MimeType: cmp.Or(im.MimeType, "image/jpeg"), Data: im.Data}})
	}
	return out
}

// geminiVersion finds the version in the name of a Gemini model, which a
// service may write with a prefix of its own.
var geminiVersion = regexp.MustCompile(`gemini-(\d+)`)

// geminiBefore3 reports whether id is a Gemini model before 3: it thinks
// within a budget of tokens rather than at a level, and its calls have no
// ids. A Gemini model without a version in its name is a later one.
func geminiBefore3(id string) bool {
	m := geminiVersion.FindStringSubmatch(strings.ToLower(id))
	return m != nil && len(m[1]) == 1 && m[1] < "3"
}

// googleThinking is the thinking a request asks of the model at the
// conversation's level, with summaries of it; nil for the model's default.
func googleThinking(r request) *gThinking {
	level, ok := thinkingLevel(r)
	switch {
	case !ok:
		return nil
	case level == ai.ThinkingOff:
		return &gThinking{ThinkingBudget: new(int)}
	case geminiBefore3(r.Model.ID):
		budget := googleBudget(r.Model.ID, level)
		return &gThinking{IncludeThoughts: true, ThinkingBudget: &budget}
	}
	v, _ := levelValue(r.Model, level)
	return &gThinking{IncludeThoughts: true, ThinkingLevel: strings.ToUpper(v)}
}

// googleBudget is the budget of tokens of a Gemini 2.5 model for a level:
// the least and the most the model takes at its ends; -1, the model's own
// choice, for any other.
func googleBudget(id string, level ai.ThinkingLevel) int {
	least, most := 128, 24576
	switch {
	case strings.Contains(id, "2.5-pro"):
		most = 32768
	case strings.Contains(id, "2.5-flash-lite"):
		least = 512
	case !strings.Contains(id, "2.5-flash"):
		return -1
	}
	switch level {
	case ai.ThinkingMinimal:
		return least
	case ai.ThinkingLow:
		return 2048
	case ai.ThinkingMedium:
		return 8192
	}
	return most
}

// The keywords of a JSON Schema whose value holds schemas: by name, or as
// one schema or a list of them.
var (
	schemaNames = map[string]bool{"properties": true, "patternProperties": true, "$defs": true, "definitions": true,
		"dependentSchemas": true}
	schemaHolders = map[string]bool{"additionalProperties": true, "propertyNames": true, "items": true, "prefixItems": true,
		"contains": true, "allOf": true, "anyOf": true, "oneOf": true, "not": true, "if": true, "then": true, "else": true}
)

// constAsEnum is schema with each const of a string or a number as an enum
// of one value: Gemini passes over const and honors enum. named says the
// keys of schema are names, not keywords.
func constAsEnum(schema any, named bool) any {
	switch s := schema.(type) {
	case []any:
		out := make([]any, len(s))
		for i, v := range s {
			out[i] = constAsEnum(v, false)
		}
		return out
	case []map[string]any:
		out := make([]any, len(s))
		for i, v := range s {
			out[i] = constAsEnum(v, false)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(s))
		for k, v := range s {
			switch {
			case named || schemaHolders[k]:
				v = constAsEnum(v, false)
			case schemaNames[k]:
				v = constAsEnum(v, true)
			}
			out[k] = v
		}
		if named || out["enum"] != nil {
			return out
		}
		switch c := out["const"].(type) {
		case string, float64, int, json.Number:
			delete(out, "const")
			out["enum"] = []any{c}
		}
		return out
	}
	return schema
}
