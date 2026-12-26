package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// toolCall is one call of a turn, on its way to its result. done says the
// result is there without the tool having run.
type toolCall struct {
	ai.ToolCall
	turn   ai.AssistantMessage
	tool   *AgentTool
	args   map[string]any
	done   bool
	result AgentToolResult
	took   time.Duration
}

func (c *toolCall) refuse(code, text string) { c.done, c.result = true, toolError(code, text) }

// toolError is an error result, in the form "error: <code>\n<text>".
func toolError(code, text string) AgentToolResult {
	r := TextResult("error: " + code + "\n" + text)
	r.IsError = true
	return r
}

// answerCalls runs the calls of a turn and adds their results to the
// conversation in the model's order. It reports whether every result said
// Terminate.
func (r *run) answerCalls(turn ai.AssistantMessage, calls []ai.ToolCall) (terminated bool) {
	cs := make([]*toolCall, len(calls))
	sequential := r.a.cfg.ToolExecution == Sequential
	for i, c := range calls {
		cs[i] = &toolCall{ToolCall: c, turn: turn, tool: r.a.tool(c.Name)}
		sequential = sequential || cs[i].tool != nil && cs[i].tool.ExecutionMode == Sequential
	}
	if sequential {
		r.oneByOne(cs)
	} else {
		r.together(cs)
	}
	return !slices.ContainsFunc(cs, func(c *toolCall) bool { return !c.result.Terminate })
}

// tool is the agent's tool called name.
func (a *Agent) tool(name string) *AgentTool {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.tools, func(t AgentTool) bool { return t.Name == name })
	if i < 0 {
		return nil
	}
	t := a.tools[i]
	return &t
}

// truncated answers the calls of an answer cut off at its length. None
// runs: their arguments may be cut off too.
func (r *run) truncated(calls []ai.ToolCall) {
	for _, call := range calls {
		c := &toolCall{ToolCall: call}
		r.a.emit(ToolExecutionStart{Call: call})
		c.refuse("truncated", fmt.Sprintf("Tool call %q was not executed: the response hit the output token limit, "+
			"so its arguments may be truncated. Re-issue the tool call with complete arguments.", call.Name))
		r.end(c)
		r.answer(call, c.result)
	}
}

func (r *run) oneByOne(cs []*toolCall) {
	for _, c := range cs {
		r.a.emit(ToolExecutionStart{Call: c.ToolCall})
		r.prepare(c)
		if !c.done {
			r.execute(c, func(u AgentToolResult) { r.a.emit(ToolExecutionUpdate{Call: c.ToolCall, Partial: u}) })
			r.finalize(c)
		}
		r.end(c)
		r.answer(c.ToolCall, c.result)
	}
}

// together prepares the calls one after the other, then runs them at the
// same time, each on a goroutine of its own. The hooks and the events stay
// on the loop's goroutine.
func (r *run) together(cs []*toolCall) {
	for _, c := range cs {
		r.a.emit(ToolExecutionStart{Call: c.ToolCall})
		if r.prepare(c); c.done {
			r.end(c)
		}
	}
	type update struct {
		c      *toolCall
		result AgentToolResult
	}
	returned, updates := make(chan *toolCall), make(chan update)
	running := 0
	for _, c := range cs {
		if c.done {
			continue
		}
		if r.ctx.Err() != nil {
			c.refuse("aborted", "Operation aborted")
			r.end(c)
			continue
		}
		running++
		go func() {
			r.execute(c, func(u AgentToolResult) { updates <- update{c, u} })
			returned <- c
		}()
	}
	for running > 0 {
		select {
		case u := <-updates:
			r.a.emit(ToolExecutionUpdate{Call: u.c.ToolCall, Partial: u.result})
		case c := <-returned:
			running--
			r.finalize(c)
			r.end(c)
		}
	}
	for _, c := range cs {
		r.answer(c.ToolCall, c.result)
	}
}

// prepare finds the tool of a call, checks its arguments and asks
// BeforeToolCall.
func (r *run) prepare(c *toolCall) {
	if r.ctx.Err() != nil {
		c.refuse("aborted", "Operation aborted")
		return
	}
	if c.tool == nil {
		c.refuse("unknown_tool", "Tool "+c.Name+" not found")
		return
	}
	call := c.ToolCall
	if c.tool.PrepareArguments != nil && call.ArgumentsError == "" {
		call.Arguments = c.tool.PrepareArguments(call.Arguments)
	}
	args, err := ai.ValidateToolArguments(c.tool.Tool, call)
	if err != nil {
		c.refuse("invalid_argument", err.Error())
		return
	}
	c.args, _ = args.(map[string]any)
	if r.a.cfg.BeforeToolCall == nil {
		return
	}
	said, err := r.a.cfg.BeforeToolCall(r.ctx, BeforeToolCallContext{AssistantMessage: c.turn, ToolCall: c.ToolCall, Args: c.args, Context: r.a.context()})
	switch {
	case r.ctx.Err() != nil:
		c.refuse("aborted", "Operation aborted")
	case err != nil:
		c.refuse("blocked", err.Error())
	case said != nil && said.Block:
		reason := said.Reason
		if reason == "" {
			reason = "Tool execution was blocked"
		}
		c.refuse("blocked", reason)
		c.result.Terminate = said.Terminate
	}
}

// execute runs the tool of c, and touches nothing but c. Updates that come
// after the tool returned are dropped.
func (r *run) execute(c *toolCall, onUpdate func(AgentToolResult)) {
	returned := make(chan struct{})
	began := time.Now()
	res, err := c.tool.Execute(r.ctx, c.ID, c.args, func(u AgentToolResult) {
		select {
		case <-returned:
		default:
			onUpdate(u)
		}
	})
	c.took = time.Since(began)
	close(returned)
	if err != nil {
		res = toolError("internal", err.Error())
	}
	c.result = res
}

// finalize asks AfterToolCall about a call that ran.
func (r *run) finalize(c *toolCall) {
	if r.a.cfg.AfterToolCall == nil {
		return
	}
	after, err := r.a.cfg.AfterToolCall(r.ctx, AfterToolCallContext{AssistantMessage: c.turn, ToolCall: c.ToolCall, Args: c.args,
		Result: c.result, IsError: c.result.IsError, Context: r.a.context()})
	switch {
	case err != nil:
		c.result = toolError("internal", err.Error())
	case after != nil:
		c.result = after.applied(c.result)
	}
}

// applied is res with the fields a sets.
func (a AfterToolCallResult) applied(res AgentToolResult) AgentToolResult {
	if a.StructuredContent != nil || a.Content != nil {
		res.StructuredContent = a.StructuredContent
	}
	if a.Content != nil {
		res.Content = a.Content
	}
	if a.Details != nil {
		res.Details = a.Details
	}
	if a.Usage != nil {
		res.Usage = a.Usage
	}
	if a.Terminate != nil {
		res.Terminate = *a.Terminate
	}
	if a.IsError != nil {
		res.IsError = *a.IsError
	}
	return res
}

func (r *run) end(c *toolCall) {
	r.a.emit(ToolExecutionEnd{Call: c.ToolCall, Result: c.result, IsError: c.result.IsError, Duration: c.took})
}

// answer adds a call's result to the conversation.
func (r *run) answer(c ai.ToolCall, res AgentToolResult) {
	m := ai.ToolResultMessage{ToolCallID: c.ID, ToolName: c.Name, Content: res.Content, IsError: res.IsError}
	r.results = append(r.results, m)
	r.a.mu.Lock()
	added := r.a.record(Message{Kind: KindToolResult, Message: m, Details: detailsJSON(res.Details)})
	r.a.mu.Unlock()
	r.a.emit(MessageAdded{Message: added})
}

// detailsJSON are a result's details as its message keeps them: nil for
// none, null or an empty object.
func detailsJSON(d any) json.RawMessage {
	if d == nil {
		return nil
	}
	raw, err := json.Marshal(d)
	if err != nil || string(raw) == "null" || string(raw) == "{}" {
		return nil
	}
	return raw
}
