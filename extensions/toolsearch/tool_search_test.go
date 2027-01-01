package toolsearch

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/extensions"
	"github.com/zero-agentic/harness/session"
)

// file is a conversation's file of entries.
type file struct {
	session.ReadonlySessionManager
	entries []session.Entry
}

func (f file) Entries() ([]session.Entry, error) { return f.entries, nil }

// host binds a runner as a stretch does, with tool_search and the tools of a
// small app, and keeps what is active.
type host struct {
	*extensions.Runner
	active []string
}

func newHost(entries ...session.Entry) *host {
	h := &host{Runner: extensions.NewRunner("", file{entries: entries}, nil)}
	h.BindCore(extensions.Actions{
		GetActiveTools: func() []string { return slices.Clone(h.active) },
		SetActiveTools: func(names []string) { h.active = names },
		GetAllTools: func() []extensions.ToolInfo {
			var out []extensions.ToolInfo
			for _, t := range h.AllRegisteredTools() {
				d := t.Definition
				out = append(out, extensions.ToolInfo{Name: d.Name, Description: d.Description, Parameters: d.Parameters, Exposure: d.Exposure})
			}
			return out
		},
	}, extensions.ContextActions{})
	h.Load("app", func(api *extensions.API) {
		for name, exposure := range map[string]extensions.ToolExposure{"read_mail": extensions.Direct, "read_settings": extensions.Deferred, "change_settings": extensions.Deferred} {
			api.RegisterTool(extensions.ToolDefinition{Name: name, Description: "Tool " + name + ".\nMore.", Exposure: exposure, Parameters: map[string]any{"type": "object"}})
		}
	})
	h.Load("tool_search", NewToolSearchExtension())
	h.active = []string{"read_mail", ToolName}
	h.Emit(extensions.SessionStartEvent{Reason: extensions.StartResume})
	return h
}

func (h *host) search(params map[string]any) (agent.AgentToolResult, error) {
	d, _ := h.ToolDefinition(ToolName)
	return d.Execute(context.Background(), "c1", params, nil, h.CreateContext())
}

func TestToolSearch(t *testing.T) {
	h := newHost()
	res, err := h.search(map[string]any{"query": "change the settings", "limit": 1.0})
	if err != nil || res.Text() != "These tools can be called from your next request on:\n- change_settings: Tool change_settings." ||
		!reflect.DeepEqual(res.Details, ToolSearchDetails{Loaded: []string{"change_settings"}}) {
		t.Errorf("%q %+v %v", res.Text(), res.Details, err)
	}
	if want := []string{"read_mail", ToolName, "change_settings"}; !slices.Equal(h.active, want) {
		t.Errorf("active %q, want %q", h.active, want)
	}
	// What is active already is not found again.
	for _, query := range []string{"change_settings", "mail"} {
		if res, err := h.search(map[string]any{"query": query}); err != nil || strings.Contains(res.Text(), "- "+query) {
			t.Errorf("%s: %q %v", query, res.Text(), err)
		}
	}
	for _, params := range []map[string]any{{"query": " "}, {"query": "x", "limit": 0.0}, {"query": "x", "limit": 1.5}} {
		if _, err := h.search(params); err == nil {
			t.Errorf("%v: no error", params)
		}
	}
}

// TestLoadedToolsStay: a conversation that goes on has the tools its earlier
// searches loaded, but for those the app no longer offers.
func TestLoadedToolsStay(t *testing.T) {
	details, err := json.Marshal(ToolSearchDetails{Loaded: []string{"read_settings", "gone", "read_mail"}})
	if err != nil {
		t.Fatal(err)
	}
	h := newHost(
		session.Entry{Type: session.TypeMessage, Kind: agent.KindToolResult, Tool: ToolName, Details: details},
		session.Entry{Type: session.TypeMessage, Kind: agent.KindToolResult, Tool: ToolName},
		session.Entry{Type: session.TypeMessage, Kind: agent.KindToolResult, Tool: "read_mail", Details: json.RawMessage(`{"loaded":["change_settings"]}`)},
	)
	if want := []string{"read_mail", ToolName, "read_settings"}; !slices.Equal(h.active, want) {
		t.Errorf("active %q, want %q", h.active, want)
	}
}
