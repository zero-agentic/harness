package extensions

import (
	"errors"
	"fmt"
	"slices"

	"github.com/zero-agentic/harness/ai"
)

// API is what an extension registers with and acts through. Each On method
// adds a handler and returns what removes it.
type API struct {
	r   *Runner
	ext *loaded
}

// on adds h to the handlers of event.
func (a *API) on(event string, h any) func() {
	e := &handlerEntry{h: h}
	a.r.mu.Lock()
	a.ext.handlers[event] = append(a.ext.handlers[event], e)
	a.r.mu.Unlock()
	return func() {
		a.r.mu.Lock()
		defer a.r.mu.Unlock()
		a.ext.handlers[event] = slices.DeleteFunc(a.ext.handlers[event], func(x *handlerEntry) bool { return x == e })
	}
}

// OnSessionStart hears that the session starts or goes on.
func (a *API) OnSessionStart(h func(Context, SessionStartEvent) error) func() {
	return a.on(evSessionStart, h)
}

// OnSessionInfoChanged hears of a change of the session's name.
func (a *API) OnSessionInfoChanged(h func(Context, SessionInfoChangedEvent) error) func() {
	return a.on(evSessionInfoChanged, h)
}

// OnSessionBeforeCompact may cancel a compaction or make it.
func (a *API) OnSessionBeforeCompact(h func(Context, SessionBeforeCompactEvent) (*SessionBeforeCompactResult, error)) func() {
	return a.on(evSessionBeforeCompact, h)
}

// OnSessionCompact hears of a compaction that was applied.
func (a *API) OnSessionCompact(h func(Context, SessionCompactEvent) error) func() {
	return a.on(evSessionCompact, h)
}

// OnSessionCompactFailed hears of a compaction that failed or was stopped.
func (a *API) OnSessionCompactFailed(h func(Context, SessionCompactFailedEvent) error) func() {
	return a.on(evSessionCompactFailed, h)
}

// OnSessionShutdown hears that the session's runtime goes.
func (a *API) OnSessionShutdown(h func(Context, SessionShutdownEvent) error) func() {
	return a.on(evSessionShutdown, h)
}

// OnContext may replace the messages of a request.
func (a *API) OnContext(h func(Context, ContextEvent) (*ContextEventResult, error)) func() {
	return a.on(evContext, h)
}

// OnContextWithSystem may replace the messages of a request after the
// OnContext handlers.
func (a *API) OnContextWithSystem(h func(Context, ContextWithSystemEvent) (*ContextEventResult, error)) func() {
	return a.on(evContextWithSystem, h)
}

// OnBeforeProviderRequest's handler returns the payload to send; nil keeps
// it.
func (a *API) OnBeforeProviderRequest(h func(Context, BeforeProviderRequestEvent) (any, error)) func() {
	return a.on(evBeforeProviderRequest, h)
}

// OnBeforeProviderHeaders may change a request's headers in place.
func (a *API) OnBeforeProviderHeaders(h func(Context, BeforeProviderHeadersEvent) error) func() {
	return a.on(evBeforeProviderHeaders, h)
}

// OnAfterProviderResponse hears of a response's status and headers.
func (a *API) OnAfterProviderResponse(h func(Context, AfterProviderResponseEvent) error) func() {
	return a.on(evAfterProviderResponse, h)
}

// OnProviderStreamEvent hears of each event a provider streams.
func (a *API) OnProviderStreamEvent(h func(Context, ProviderStreamEvent) error) func() {
	return a.on(evProviderStreamEvent, h)
}

// OnBeforeAgentStart may add a message to a run or replace its system prompt.
func (a *API) OnBeforeAgentStart(h func(Context, BeforeAgentStartEvent) (*BeforeAgentStartResult, error)) func() {
	return a.on(evBeforeAgentStart, h)
}

// OnAgentStart hears that a run starts.
func (a *API) OnAgentStart(h func(Context, AgentStartEvent) error) func() {
	return a.on(evAgentStart, h)
}

// OnAgentEnd hears that a run ended, with the messages it added.
func (a *API) OnAgentEnd(h func(Context, AgentEndEvent) error) func() {
	return a.on(evAgentEnd, h)
}

// OnAgentBeforeSettle may add entries or ask for one more request before the
// session settles.
func (a *API) OnAgentBeforeSettle(h func(Context, AgentBeforeSettleEvent) (*BoundaryResult, error)) func() {
	return a.on(evAgentBeforeSettle, h)
}

// OnAgentSettled hears that nothing more runs.
func (a *API) OnAgentSettled(h func(Context, AgentSettledEvent) error) func() {
	return a.on(evAgentSettled, h)
}

// OnUIPromptStart hears that the session waits on a question.
func (a *API) OnUIPromptStart(h func(Context, UIPromptStartEvent) error) func() {
	return a.on(evUIPromptStart, h)
}

// OnUIPromptEnd hears that it no longer waits.
func (a *API) OnUIPromptEnd(h func(Context, UIPromptEndEvent) error) func() {
	return a.on(evUIPromptEnd, h)
}

// OnTurnStart hears that a turn starts.
func (a *API) OnTurnStart(h func(Context, TurnStartEvent) error) func() {
	return a.on(evTurnStart, h)
}

// OnTurnEnd may add entries or ask for one more request after a turn.
func (a *API) OnTurnEnd(h func(Context, TurnEndEvent) (*BoundaryResult, error)) func() {
	return a.on(evTurnEnd, h)
}

// OnMessageStart hears that a message starts.
func (a *API) OnMessageStart(h func(Context, MessageStartEvent) error) func() {
	return a.on(evMessageStart, h)
}

// OnMessageUpdate hears of each event of an answer as it streams.
func (a *API) OnMessageUpdate(h func(Context, MessageUpdateEvent) error) func() {
	return a.on(evMessageUpdate, h)
}

// OnMessageEnd may replace a message that ended with one of the same kind.
func (a *API) OnMessageEnd(h func(Context, MessageEndEvent) (*MessageEndEventResult, error)) func() {
	return a.on(evMessageEnd, h)
}

// OnToolExecutionStart hears that a call starts.
func (a *API) OnToolExecutionStart(h func(Context, ToolExecutionStartEvent) error) func() {
	return a.on(evToolExecutionStart, h)
}

// OnToolExecutionUpdate hears of a call's partial result.
func (a *API) OnToolExecutionUpdate(h func(Context, ToolExecutionUpdateEvent) error) func() {
	return a.on(evToolExecutionUpdate, h)
}

// OnToolExecutionEnd hears that a call ended.
func (a *API) OnToolExecutionEnd(h func(Context, ToolExecutionEndEvent) error) func() {
	return a.on(evToolExecutionEnd, h)
}

// OnModelSelect hears that another model was chosen.
func (a *API) OnModelSelect(h func(Context, ModelSelectEvent) error) func() {
	return a.on(evModelSelect, h)
}

// OnThinkingLevelSelect hears that another thinking level was chosen.
func (a *API) OnThinkingLevelSelect(h func(Context, ThinkingLevelSelectEvent) error) func() {
	return a.on(evThinkingLevelSelect, h)
}

// OnInput may change or handle the person's input before the agent takes it.
func (a *API) OnInput(h func(Context, InputEvent) (*InputEventResult, error)) func() {
	return a.on(evInput, h)
}

// OnToolCall's handler may change e.Input in place.
func (a *API) OnToolCall(h func(Context, *ToolCallEvent) (*ToolCallEventResult, error)) func() {
	return a.on(evToolCall, h)
}

// OnToolResult may change a call's result field by field.
func (a *API) OnToolResult(h func(Context, ToolResultEvent) (*ToolResultEventResult, error)) func() {
	return a.on(evToolResult, h)
}

// OnMcpServersChange hears that an extension registered or unregistered an
// MCP server after the session started.
func (a *API) OnMcpServersChange(h func(Context, McpServersChangeEvent) error) func() {
	return a.on(evMcpServersChange, h)
}

// RegisterTool registers a tool the model may call; its Parameters must be
// an object schema.
func (a *API) RegisterTool(d ToolDefinition) {
	if d.Parameters == nil {
		panic(fmt.Sprintf("extensions: tool %q registered by %q must define an object parameter schema", d.Name, a.ext.path))
	}
	a.r.mu.Lock()
	t := RegisteredTool{Definition: d, SourceInfo: SourceInfo{Path: a.ext.path}}
	if i := slices.IndexFunc(a.ext.tools, func(r RegisteredTool) bool { return r.Definition.Name == d.Name }); i >= 0 {
		a.ext.tools[i] = t
	} else {
		a.ext.tools = append(a.ext.tools, t)
	}
	a.r.mu.Unlock()
	if f := a.r.bindings().RefreshTools; f != nil {
		f()
	}
}

// GetActiveTools are the names of the tools the model is offered.
func (a *API) GetActiveTools() []string { return a.r.ActiveTools() }

// SetActiveTools makes names, those registered, the tools the model is
// offered from its next turn.
func (a *API) SetActiveTools(names []string) {
	if f := a.r.bindings().SetActiveTools; f != nil {
		f(names)
	}
}

// GetAllTools lists every registered tool.
func (a *API) GetAllTools() []ToolInfo {
	if f := a.r.bindings().GetAllTools; f != nil {
		return f()
	}
	return nil
}

// SendMessage sends a custom message to the session.
func (a *API) SendMessage(m CustomMessage, o SendOptions) {
	if f := a.r.bindings().SendMessage; f != nil {
		f(m, o)
	}
}

// SendUserMessage sends a message as the person's; it always starts a turn.
func (a *API) SendUserMessage(content []ai.Content, o SendUserOptions) {
	if f := a.r.bindings().SendUserMessage; f != nil {
		f(content, o)
	}
}

// AppendEntry keeps data in the session's file; the model never reads it.
func (a *API) AppendEntry(customType string, data any) {
	if f := a.r.bindings().AppendEntry; f != nil {
		f(customType, data)
	}
}

// AppendUsage records what a model spent outside the session's messages.
func (a *API) AppendUsage(r UsageRecord) {
	if f := a.r.bindings().AppendUsage; f != nil {
		f(r)
	}
}

// SetSessionName names the session; empty takes its name away.
func (a *API) SetSessionName(name string) {
	if f := a.r.bindings().SetSessionName; f != nil {
		f(name)
	}
}

// GetSessionName is the session's name, empty for none.
func (a *API) GetSessionName() string {
	if f := a.r.bindings().GetSessionName; f != nil {
		return f()
	}
	return ""
}

// GetSettings is a copy of the settings.
func (a *API) GetSettings() Settings {
	if f := a.r.bindings().GetSettings; f != nil {
		return f()
	}
	return Settings{}
}

// SetModel makes m the session's model; false when its provider has no
// key.
func (a *API) SetModel(m ai.Model) bool {
	if f := a.r.bindings().SetModel; f != nil {
		return f(m)
	}
	return false
}

// GetThinkingLevel is the session's level.
func (a *API) GetThinkingLevel() ai.ThinkingLevel {
	if f := a.r.bindings().GetThinkingLevel; f != nil {
		return f()
	}
	return ""
}

// SetThinkingLevel sets the level, clamped to the model.
func (a *API) SetThinkingLevel(l ai.ThinkingLevel) {
	if f := a.r.bindings().SetThinkingLevel; f != nil {
		f(l)
	}
}

// RegisterProvider adds a provider of models, or replaces the one of its
// name.
func (a *API) RegisterProvider(name string, c ProviderConfig) {
	if f := a.r.bindings().RegisterProvider; f != nil {
		f(name, c)
	}
}

// UnregisterProvider removes a provider an extension registered.
func (a *API) UnregisterProvider(name string) {
	if f := a.r.bindings().UnregisterProvider; f != nil {
		f(name)
	}
}

// RegisterVirtualModel adds a model that stands for others.
func (a *API) RegisterVirtualModel(m VirtualModel) {
	if f := a.r.bindings().RegisterVirtualModel; f != nil {
		f(m)
	}
}

// UnregisterVirtualModel removes a virtual model.
func (a *API) UnregisterVirtualModel(provider, id string) {
	if f := a.r.bindings().UnregisterVirtualModel; f != nil {
		f(provider, id)
	}
}

// ErrMcpServerTaken: another extension registered an MCP server of the
// name.
var ErrMcpServerTaken = errors.New("extensions: another extension registered the MCP server")

// RegisterMcpServer registers an MCP server for the session; a name the
// extension registered before is replaced. After the session is bound,
// mcp_servers_change fires.
func (a *API) RegisterMcpServer(name string, c McpServerConfig) error {
	a.r.mu.Lock()
	i := slices.IndexFunc(a.r.mcpServers, func(s RegisteredMcpServer) bool { return s.Name == name })
	switch {
	case i >= 0 && a.r.mcpServers[i].ExtensionPath != a.ext.path:
		a.r.mu.Unlock()
		return ErrMcpServerTaken
	case i >= 0:
		a.r.mcpServers[i].Config = c
	default:
		a.r.mcpServers = append(a.r.mcpServers, RegisteredMcpServer{Name: name, Config: c, ExtensionPath: a.ext.path})
	}
	a.r.mu.Unlock()
	a.r.mcpChanged()
	return nil
}

// UnregisterMcpServer removes an MCP server the extension registered.
func (a *API) UnregisterMcpServer(name string) {
	a.r.mu.Lock()
	n := len(a.r.mcpServers)
	a.r.mcpServers = slices.DeleteFunc(a.r.mcpServers, func(s RegisteredMcpServer) bool {
		return s.Name == name && s.ExtensionPath == a.ext.path
	})
	gone := len(a.r.mcpServers) < n
	a.r.mu.Unlock()
	if gone {
		a.r.mcpChanged()
	}
}

// GetMcpServers are the MCP servers the extensions registered.
func (a *API) GetMcpServers() []RegisteredMcpServer {
	a.r.mu.Lock()
	defer a.r.mu.Unlock()
	return slices.Clone(a.r.mcpServers)
}

// Events is the bus the extensions share.
func (a *API) Events() *EventBus { return a.r.bus }

// mcpChanged fires mcp_servers_change once the runner is bound.
func (r *Runner) mcpChanged() {
	r.mu.Lock()
	bound, servers := r.bound, slices.Clone(r.mcpServers)
	r.mu.Unlock()
	if bound {
		r.Emit(McpServersChangeEvent{Servers: servers})
	}
}
