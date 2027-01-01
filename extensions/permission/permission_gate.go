// Package permission holds extensions that stand between a call and its tool:
// a gate that allows a call, refuses it or asks the person first, and a
// matcher of protected paths for the app's rules. The rules are the app's.
package permission

import (
	"slices"

	"github.com/zero-agentic/harness/extensions"
	"github.com/zero-agentic/harness/tools"
)

// Verdict is what becomes of a call.
type Verdict string

const (
	Allow Verdict = "allow"
	// Ask has the person decide.
	Ask  Verdict = "ask"
	Deny Verdict = "deny"
)

// Call is a call of a tool, before it runs.
type Call struct {
	extensions.ToolCallEvent
	// Annotations are the tool's.
	Annotations extensions.ToolAnnotations
	// Target is what a call of a file tool is about, nil for another tool.
	Target *tools.Target
}

// GateOptions are an app's rules.
type GateOptions struct {
	// Judge says what becomes of a call. Its reason is a sentence that tells
	// the model why a call is denied.
	Judge func(c Call) (v Verdict, reason string)
	// Ask has the person decide on a call, and waits for it; false refuses.
	Ask func(ctx extensions.Context, c Call) (bool, error)
}

// NewPermissionGate is an extension that lets no call run before o allowed it.
func NewPermissionGate(o GateOptions) extensions.Extension {
	return func(api *extensions.API) {
		api.OnToolCall(func(ctx extensions.Context, e *extensions.ToolCallEvent) (*extensions.ToolCallEventResult, error) {
			c := Call{ToolCallEvent: *e}
			all := api.GetAllTools()
			if i := slices.IndexFunc(all, func(t extensions.ToolInfo) bool { return t.Name == e.ToolName }); i >= 0 {
				c.Annotations = all[i].Annotations
			}
			target, isFile, err := tools.TargetOf(e.ToolName, e.Input, ctx.Cwd())
			if err != nil {
				return nil, err
			}
			if isFile {
				c.Target = &target
			}
			v, reason := o.Judge(c)
			if v == Ask {
				yes, err := o.Ask(ctx, c)
				if err != nil {
					return nil, err
				}
				if yes {
					v = Allow
				} else {
					reason = "The person did not allow this call."
				}
			}
			if v == Allow {
				return nil, nil
			}
			return &extensions.ToolCallEventResult{Block: true, Reason: reason}, nil
		})
	}
}
