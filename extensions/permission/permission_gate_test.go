package permission

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/extensions"
	"github.com/zero-agentic/harness/tools"
)

// gated is a runner with a tool that changes something and the gate of o.
func gated(cwd string, o GateOptions) *extensions.Runner {
	r := extensions.NewRunner(cwd, nil, nil)
	r.BindCore(extensions.Actions{GetAllTools: func() []extensions.ToolInfo {
		var out []extensions.ToolInfo
		for _, t := range r.AllRegisteredTools() {
			out = append(out, extensions.ToolInfo{Name: t.Definition.Name, Annotations: t.Definition.Annotations})
		}
		return out
	}}, extensions.ContextActions{})
	r.Load("tools", func(api *extensions.API) {
		api.RegisterTool(extensions.ToolDefinition{Name: "change", Parameters: map[string]any{"type": "object"}, Annotations: extensions.ToolAnnotations{ReadOnlyHint: new(false)},
			Execute: func(context.Context, string, map[string]any, func(agent.AgentToolResult), extensions.Context) (agent.AgentToolResult, error) {
				return agent.TextResult(""), nil
			}})
	})
	r.Load("gate", NewPermissionGate(o))
	return r
}

func TestPermissionGate(t *testing.T) {
	failed := errors.New("the window closed")
	for name, c := range map[string]struct {
		verdict Verdict
		yes     bool
		err     error
		want    *extensions.ToolCallEventResult
	}{
		"allowed":             {verdict: Allow},
		"denied":              {verdict: Deny, yes: true, want: &extensions.ToolCallEventResult{Block: true, Reason: "Not in this mode."}},
		"asked, yes":          {verdict: Ask, yes: true},
		"asked, no":           {verdict: Ask, want: &extensions.ToolCallEventResult{Block: true, Reason: "The person did not allow this call."}},
		"asked, and it broke": {verdict: Ask, yes: true, err: failed},
	} {
		asked := 0
		r := gated("/work", GateOptions{
			Judge: func(Call) (Verdict, string) { return c.verdict, "Not in this mode." },
			Ask:   func(extensions.Context, Call) (bool, error) { asked++; return c.yes, c.err },
		})
		got, err := r.EmitToolCall(&extensions.ToolCallEvent{ToolName: "change"})
		if !errors.Is(err, c.err) || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		if (asked == 1) != (c.verdict == Ask) {
			t.Errorf("%s: asked %d times", name, asked)
		}
	}
}

func TestPermissionGateTellsTheCall(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var heard []Call
	r := gated(dir, GateOptions{Judge: func(c Call) (Verdict, string) { heard = append(heard, c); return Allow, "" }})
	change := extensions.ToolCallEvent{ToolCallID: "c1", ToolName: "change", Input: map[string]any{"path": "a.txt"}}
	write := extensions.ToolCallEvent{ToolCallID: "c2", ToolName: "write", Input: map[string]any{"path": "a.txt"}}
	for _, e := range []extensions.ToolCallEvent{change, write} {
		if _, err := r.EmitToolCall(&e); err != nil {
			t.Fatal(err)
		}
	}
	want := []Call{
		{ToolCallEvent: change, Annotations: extensions.ToolAnnotations{ReadOnlyHint: new(false)}},
		{ToolCallEvent: write, Target: &tools.Target{Path: filepath.Join(dir, "a.txt"), Writes: true}},
	}
	if !reflect.DeepEqual(heard, want) {
		t.Errorf("heard %+v", heard)
	}
}
