package api

import (
	"testing"

	"github.com/zero-agentic/harness/ai"
)

// What went wrong is told by the service's words where its status alone
// does not: Google and AWS have statuses of their own for a wrong key.
func TestErrorBodies(t *testing.T) {
	for _, tt := range []struct {
		status        int
		body, message string
		kind          ai.ErrorKind
	}{
		{400, `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT"}}`, "API key not valid. Please pass a valid API key.", ai.ErrAuth},
		{404, `[{"error":{"code":404,"message":"No such model."}}]`, "No such model.", ai.ErrNotFound},
		{403, `{"message":"The security token included in the request is invalid."}`, "The security token included in the request is invalid.", ai.ErrAuth},
		{403, `{"Message":"User is not authorized to perform: bedrock:InvokeModelWithResponseStream"}`, "User is not authorized to perform: bedrock:InvokeModelWithResponseStream", ai.ErrForbidden},
		{400, `{"message":"Input is too long for requested model."}`, "Input is too long for requested model.", ai.ErrOverflow},
	} {
		message := errorMessage([]byte(tt.body))
		if kind := kindOf(tt.status, message); message != tt.message || kind != tt.kind {
			t.Errorf("%d %s: %q, %s", tt.status, tt.body, message, kind)
		}
	}
}
