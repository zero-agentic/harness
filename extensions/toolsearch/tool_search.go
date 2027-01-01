// Package toolsearch is the tool_search tool: the model finds the tools it was
// not offered up front (extensions.Deferred) by what they do, and is offered
// the matches from its next request on.
package toolsearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/extensions"
	"github.com/zero-agentic/harness/session"
)

// ToolName is the tool's name.
const ToolName = "tool_search"

// DefaultLimit is how many tools a search loads at most when it names no
// limit.
const DefaultLimit = 8

// ToolSearchDetails are the details of a search's result.
type ToolSearchDetails struct {
	// Loaded are the names of the tools the search loaded.
	Loaded []string `json:"loaded"`
}

// NewToolSearchExtension registers tool_search. What a conversation loaded
// stays loaded as it goes on.
func NewToolSearchExtension() extensions.Extension {
	return func(api *extensions.API) {
		api.RegisterTool(newToolDefinition(api))
		api.OnSessionStart(func(ctx extensions.Context, _ extensions.SessionStartEvent) error {
			if len(deferred(api)) == 0 {
				return nil
			}
			entries, err := ctx.SessionManager().Entries()
			if err != nil {
				return err
			}
			load(api, loadedIn(entries))
			return nil
		})
	}
}

func newToolDefinition(api *extensions.API) extensions.ToolDefinition {
	return extensions.ToolDefinition{
		Name:  ToolName,
		Label: ToolName,
		Description: "Searches the tools that are not offered up front, by their names, descriptions and parameters, and loads the best matches: " +
			"they can be called from the next request on. Search before you say that something cannot be done.",
		PromptSnippet: "Search for tools that are not loaded yet and load the matches",
		Annotations:   extensions.ToolAnnotations{ReadOnlyHint: new(true)},
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "What the tool should do, in English, or its name."},
				"limit": map[string]any{"type": "integer", "description": fmt.Sprintf("The most tools to load. Defaults to %d.", DefaultLimit)},
			},
			"required": []string{"query"},
		},
		// Two searches of one answer would each set the tools without the
		// other's.
		ExecutionMode: agent.Sequential,
		Execute: func(_ context.Context, _ string, params map[string]any, _ func(agent.AgentToolResult), _ extensions.Context) (agent.AgentToolResult, error) {
			query, _ := params["query"].(string)
			if strings.TrimSpace(query) == "" {
				return agent.AgentToolResult{}, errors.New("The query is empty.")
			}
			limit := float64(DefaultLimit)
			if l, ok := params["limit"].(float64); ok {
				limit = l
			}
			if limit < 1 || limit != math.Trunc(limit) {
				return agent.AgentToolResult{}, errors.New("The limit must be a whole number above 0.")
			}
			return search(api, query, int(min(limit, math.MaxInt32))), nil
		},
	}
}

func search(api *extensions.API, query string, limit int) agent.AgentToolResult {
	tools := deferred(api)
	var names, lines []string
	for _, i := range rank(query, tools, limit) {
		first, _, _ := strings.Cut(strings.TrimSpace(tools[i].Description), "\n")
		names = append(names, tools[i].Name)
		lines = append(lines, "- "+tools[i].Name+": "+first)
	}
	if len(names) == 0 {
		return agent.TextResult("No matching tools found.")
	}
	load(api, names)
	res := agent.TextResult("These tools can be called from your next request on:\n" + strings.Join(lines, "\n"))
	res.Details = ToolSearchDetails{Loaded: names}
	return res
}

// deferred are the tools a search may still load.
func deferred(api *extensions.API) []extensions.ToolInfo {
	active := api.GetActiveTools()
	return slices.DeleteFunc(api.GetAllTools(), func(t extensions.ToolInfo) bool {
		return t.Exposure != extensions.Deferred || slices.Contains(active, t.Name)
	})
}

// load offers the model the deferred tools called names, after those it has:
// what comes before them in a request stays cached.
func load(api *extensions.API, names []string) {
	active, tools := api.GetActiveTools(), deferred(api)
	n := len(active)
	for _, name := range names {
		if slices.ContainsFunc(tools, func(t extensions.ToolInfo) bool { return t.Name == name }) && !slices.Contains(active, name) {
			active = append(active, name)
		}
	}
	if len(active) > n {
		api.SetActiveTools(active)
	}
}

// loadedIn are the tools the searches of a conversation loaded, in order.
func loadedIn(entries []session.Entry) []string {
	var out []string
	for _, e := range entries {
		if e.Kind != agent.KindToolResult || e.Tool != ToolName {
			continue
		}
		var d ToolSearchDetails
		if json.Unmarshal(e.Details, &d) == nil {
			out = append(out, d.Loaded...)
		}
	}
	return out
}
