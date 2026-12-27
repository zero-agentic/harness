package api

import (
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strings"

	"github.com/zero-agentic/harness/ai"
)

// errorMessage is the message of an error's body: error.message, which
// Vertex AI may answer in a list of one, message (AWS's), detail.message
// (TypeSafe's, whose type alone says an overflow), the title of a web
// page, or the start of the body. A firewall in front of the API, such as
// Cloudflare's, answers with a web page whose start is only markup and
// whose title says what happened.
func errorMessage(data []byte) string {
	var list []json.RawMessage
	if json.Unmarshal(data, &list) == nil && len(list) == 1 {
		data = list[0]
	}
	var e struct {
		Error   json.RawMessage `json:"error"`
		Detail  json.RawMessage `json:"detail"`
		Message json.RawMessage `json:"message"`
	}
	if json.Unmarshal(data, &e) == nil && len(e.Error) > 0 {
		var m struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(e.Error, &m) == nil && m.Message != "" {
			return m.Message
		}
		var s string
		if json.Unmarshal(e.Error, &s) == nil && s != "" {
			return s
		}
	}
	var d struct {
		Type    string `json:"error_type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(e.Detail, &d) == nil && d.Message != "" {
		if ai.OverflowMessage(d.Type) {
			return d.Type + ": " + d.Message
		}
		return d.Message
	}
	var s string
	if json.Unmarshal(e.Message, &s) == nil && s != "" {
		return s
	}
	s = strings.TrimSpace(string(data))
	if t := pageTitle(s); t != "" {
		s = t
	}
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

// titleTag finds the title of a web page.
var titleTag = regexp.MustCompile(`(?is)<title(?:\s[^>]*)?>(.*?)</title\s*>`)

// pageTitle is the title of the web page s, its words on one line; empty
// when s is no web page or its title is empty.
func pageTitle(s string) string {
	if !strings.HasPrefix(s, "<") {
		return ""
	}
	m := titleTag.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return strings.Join(strings.Fields(html.UnescapeString(m[1])), " ")
}

// kindOf is the kind of an error answered with status and message.
func kindOf(status int, message string) ai.ErrorKind {
	m := strings.ToLower(message)
	switch {
	case status == http.StatusUnauthorized || (status == http.StatusBadRequest || status == http.StatusForbidden) && keyRefused(m):
		return ai.ErrAuth
	case status == http.StatusForbidden:
		return ai.ErrForbidden
	case status == http.StatusPaymentRequired:
		return ai.ErrCredit
	case status == http.StatusRequestEntityTooLarge ||
		status >= 400 && status < 500 && status != http.StatusTooManyRequests && ai.OverflowMessage(message):
		return ai.ErrOverflow
	case status >= 400 && status < 500 && status != http.StatusTooManyRequests && pointsAtResponses(m):
		// "Function tools with reasoning effort are not supported for …
		// in /v1/chat/completions. To use function tools, use
		// /v1/responses or set reasoning_effort to 'none'."
		return ai.ErrToolsAPI
	case status == http.StatusNotFound:
		return ai.ErrNotFound
	case status == http.StatusTooManyRequests:
		return ai.ErrRate
	case status >= 500:
		return ai.ErrServer
	case toolsUnsupported(m):
		return ai.ErrNoTools
	}
	return ai.ErrRejected
}

// keyRefused reports whether a service's message, lowercase, says the key
// is wrong: Google answers it with 400 and AWS with 403.
func keyRefused(m string) bool {
	for _, s := range []string{
		"api key not valid", "api key expired", "make sure your api key is valid",
		"the security token included in the request is", "the request signature we calculated does not match",
	} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

// pointsAtResponses reports whether a service's message, lowercase, says
// the model calls tools only through the Responses API, or only without
// reasoning.
func pointsAtResponses(m string) bool {
	if strings.Contains(m, "/responses") || strings.Contains(m, "responses api") {
		return true
	}
	return strings.Contains(m, "reasoning") && mentionsTools(m)
}

// mentionsTools reports whether a message of the service's, lowercase,
// speaks of tools.
func mentionsTools(m string) bool {
	return strings.Contains(m, "tool") || strings.Contains(m, "function")
}

// toolsRefused reports whether an error's message is about the request's
// tools or the model's reasoning, not its pictures: a request with
// pictures that failed so is not one to send again without them.
func toolsRefused(msg string) bool {
	m := strings.ToLower(msg)
	return mentionsTools(m) || strings.Contains(m, "reasoning") || strings.Contains(m, "/responses")
}

// toolsUnsupported reports whether the service's message, lowercase, says
// the model takes no tools.
func toolsUnsupported(m string) bool {
	if !mentionsTools(m) {
		return false
	}
	for _, s := range []string{"support", "not enabled", "not available", "not allowed", "disabled"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}
