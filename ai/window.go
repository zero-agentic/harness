package ai

import "slices"

// imageChars is what a picture counts as: about 1,500 tokens.
const imageChars = 6000

// EstimateTokens is about how many tokens m takes in a request.
func EstimateTokens(m Message) int64 {
	chars := 0
	switch m := m.(type) {
	case UserMessage:
		chars = len(m.Text())
		switch n := len(m.Images()); {
		case m.Cleared && n > 0:
			chars += len(ClearedText)
		default:
			chars += imageChars * n
		}
	case AssistantMessage:
		for _, c := range m.Content {
			switch c := c.(type) {
			case TextContent:
				chars += len(c.Text)
			case ThinkingContent:
				chars += len(c.Thinking)
			case ToolCall:
				args, _ := Marshal(c.Arguments)
				chars += len(c.Name) + len(args)
			case OpaqueContent:
				chars += len(c.JSON)
			}
		}
	case ToolResultMessage:
		if m.Cleared {
			chars = len(ClearedText)
		} else {
			chars = len(m.Text()) + imageChars*len(m.Images())
		}
	}
	return CharTokens(chars)
}

// CharTokens is about how many tokens a text of that many characters takes,
// at 4 characters a token.
func CharTokens(chars int) int64 { return int64(chars+3) / 4 }

// EstimateContext is the size of a request of c in tokens: the usage of
// the last answer that tells the context's size, and an estimate of the
// messages after that answer; with no such answer, an estimate of the
// system prompt, the tools and every message.
func EstimateContext(c Context) int64 {
	var tokens int64
	from := 0
	for i, m := range slices.Backward(c.Messages) {
		if a, ok := m.(AssistantMessage); ok {
			if u, ok := ContextUsage(a); ok {
				tokens, from = ContextTokens(u), i+1
				break
			}
		}
	}
	if from == 0 {
		chars := len(c.SystemPrompt)
		for _, t := range c.Tools {
			parameters, _ := Marshal(t.Parameters)
			chars += len(t.Name) + len(t.Description) + len(parameters)
		}
		tokens = CharTokens(chars)
	}
	for _, m := range c.Messages[from:] {
		tokens += EstimateTokens(m)
	}
	return tokens
}

// ContextTokens is the context an answer's usage says the request had, the
// answer included.
func ContextTokens(u Usage) int64 {
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}

// ContextUsage is m's usage, when it tells the context's size: not for a
// failed or cut-off answer, nor one without usage.
func ContextUsage(m AssistantMessage) (Usage, bool) {
	ok := m.StopReason != StopReasonError && m.StopReason != StopReasonAborted && ContextTokens(m.Usage) > 0
	return m.Usage, ok
}

// LongestAnswer is how many tokens an answer of m may have, thinking
// included: the model's longest, at most 64,000, which leaves the highest
// levels room to think; 16,000 when the model's is unknown.
func LongestAnswer(m Model) int {
	if m.MaxTokens <= 0 {
		return 16000
	}
	return min(m.MaxTokens, 64000)
}

// What AnswerRoom keeps to: leastAnswer is what an answer may have in a
// window that is full by the estimate, enough for the smallest thinking
// budget and some words; wideAnswer is the room worth giving up for a
// wider margin.
const (
	leastAnswer = 2048
	wideAnswer  = 32768
)

// AnswerRoom is LongestAnswer as far as a request of c leaves room for it
// in the window of m: a service refuses a request whose input and longest
// answer are over the window together. A margin stays free for an input
// larger than estimated: 15% of it while that leaves a wide answer, else a
// sixteenth of the window, at most 4,096.
func AnswerRoom(m Model, c Context) int {
	longest := LongestAnswer(m)
	if m.ContextWindow <= 0 {
		return longest
	}
	input, margin := int(EstimateContext(c)), min(m.ContextWindow/16, 4096)
	room := m.ContextWindow - input - max(margin, input*15/100)
	if room < wideAnswer {
		room = min(wideAnswer, m.ContextWindow-input-margin)
	}
	return min(longest, max(room, leastAnswer))
}
