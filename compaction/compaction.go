// Package compaction keeps a conversation within its model's window: it
// summarizes the older messages with the model and keeps the newest as
// they are. It works on the agent's wire and never writes anything; the
// summary requests go through a StreamFunc.
package compaction

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
)

// Settings say when to compact and how much to keep. They are the app's to
// choose, for each model.
type Settings struct {
	// Enabled says to compact before a request and after an overflow; a
	// compaction that was asked for (agent.CompactManual) runs all the same.
	Enabled bool
	// ReserveTokens is the room left in the window for the next answer: a
	// context larger than the window less this is compacted.
	ReserveTokens int64
	// KeepRecentTokens is about how much of the newest context stays as it
	// is.
	KeepRecentTokens int64
}

// DefaultSettings are the settings for a window of that many tokens, 0 when
// it is unknown: a reserve of 16,384 and 20,000 kept, each at most a quarter
// of the window, which leaves half of it to the system prompt, the summary
// and the turns until the next one.
func DefaultSettings(window int64) Settings {
	s := Settings{Enabled: true, ReserveTokens: 16384, KeepRecentTokens: 20000}
	if window > 0 {
		s.ReserveTokens, s.KeepRecentTokens = min(s.ReserveTokens, window/4), min(s.KeepRecentTokens, window/4)
	}
	return s
}

// Hooks are the application's part of a compaction. Each nil hook is the
// default.
type Hooks struct {
	// TurnStart says a message of the log starts a turn. A send starts one
	// when one of its parts does. Nil is KindSaid and KindSummary.
	TurnStart func(m agent.Message) bool
	// CustomInstructions are an additional focus: the summary requests
	// end with them as an additional focus.
	CustomInstructions string
	// Details makes the compaction's own data from the previous one's and
	// the log messages being summarized, and the text appended to the
	// model's summary. Nil keeps the previous data and appends nothing.
	Details func(prev json.RawMessage, summarized []agent.Message) (json.RawMessage, string)
}

// StreamFunc makes a request: ai.Models.Stream, or what stands in for it.
type StreamFunc func(ctx context.Context, m ai.Model, c ai.Context, o ai.Options) iter.Seq[ai.AssistantMessageEvent]

var (
	// ErrIncomplete: the summary hit the model's output limit.
	ErrIncomplete = errors.New("generation hit the token cap and the summary is incomplete")
	// ErrToolCall: the model called a tool instead of summarizing.
	ErrToolCall = errors.New("the model called a tool")
	// ErrRefused: the model declined to summarize.
	ErrRefused = errors.New("the model declined")
)

// ShouldCompact says a context of tokens no longer leaves the reserve free
// in a window of that many tokens. An unknown window (0) never does.
func ShouldCompact(tokens, window int64, s Settings) bool {
	return s.Enabled && window > 0 && tokens > window-s.ReserveTokens
}

// SummaryInputTokens is an estimate of the input of a request that
// summarizes msgs whole: the system prompt, msgs as Compact serializes
// them, and the longer of the instructions.
func SummaryInputTokens(msgs []ai.Message, h Hooks) int64 {
	return ai.CharTokens(len(systemPrompt) + len(Serialize(msgs)) + max(len(summaryPrompt), len(updatePrompt)+len("<previous-summary>\n\n</previous-summary>\n\n")) +
		len(focus(h.CustomInstructions)) + len("<conversation>\n\n</conversation>\n\n"))
}

// focus is what the summary requests add of custom instructions.
func focus(instructions string) string {
	if instructions == "" {
		return ""
	}
	return "\n\nAdditional focus: " + instructions
}

// Cut is where a compaction cuts the wire.
type Cut struct {
	// FirstKept is the index of the first message kept.
	FirstKept int
	// TurnStart is the index of the start of the turn the cut splits, -1
	// when it splits none; Split says it splits one.
	TurnStart int
	Split     bool
}

// FindCutPoint finds where to cut wire[start:] so that about keepRecent
// tokens stay. turnStart[i] says wire[i] starts a turn. The cut is never
// at a result, so a result stays with its call.
func FindCutPoint(wire []ai.Message, turnStart []bool, start int, keepRecent int64) Cut {
	var points []int
	for i := start; i < len(wire); i++ {
		if _, ok := wire[i].(ai.ToolResultMessage); !ok {
			points = append(points, i)
		}
	}
	if len(points) == 0 {
		return Cut{FirstKept: start, TurnStart: -1}
	}
	cut := points[0]
	var kept int64
	for i := len(wire) - 1; i >= start; i-- {
		t := ai.EstimateTokens(wire[i])
		if t == 0 {
			continue
		}
		if kept += t; kept >= keepRecent {
			j, _ := slices.BinarySearch(points, i)
			cut = points[min(j, len(points)-1)]
			break
		}
	}
	if turnStart[cut] {
		return Cut{FirstKept: cut, TurnStart: -1}
	}
	for i := cut - 1; i >= start; i-- {
		if turnStart[i] {
			return Cut{FirstKept: cut, TurnStart: i, Split: true}
		}
	}
	return Cut{FirstKept: cut, TurnStart: -1}
}

// Preparation is what a compaction summarizes and what it keeps.
type Preparation struct {
	// FirstKept is the index in the wire of the first message kept, and
	// FirstKeptID its id.
	FirstKept   int
	FirstKeptID string
	// History is summarized; TurnPrefix, the start of the turn the cut
	// splits, is summarized apart.
	History    []ai.Message
	TurnPrefix []ai.Message
	Split      bool
	// Summarized are the log messages of History and TurnPrefix.
	Summarized   []agent.Message
	TokensBefore int64
	Previous     *agent.Compaction
}

// Prepare decides whether to compact r, and finds what to summarize and
// what to keep of it. It reports false when there is nothing to summarize
// and, before a request (agent.CompactThreshold), when the context leaves
// the reserve free or would not after a summary either.
func Prepare(r agent.CompactRequest, s Settings, h Hooks) (*Preparation, bool) {
	window := int64(r.Model.ContextWindow)
	before := ai.EstimateContext(ai.Context{SystemPrompt: r.SystemPrompt, Messages: r.Wire, Tools: r.Tools})
	switch r.Reason {
	case agent.CompactThreshold:
		if !ShouldCompact(before, window, s) {
			return nil, false
		}
	case agent.CompactOverflow:
		if !s.Enabled {
			return nil, false
		}
		// The window may be unknown or smaller than said: what stays is well
		// below what did not fit.
		s.KeepRecentTokens = min(s.KeepRecentTokens, before/2)
	}
	s.KeepRecentTokens = inEstimates(s.KeepRecentTokens, before, r)
	start := 0
	if r.Previous != nil {
		start = min(1, len(r.Wire))
	}
	parts := partsOf(r)
	isStart := h.TurnStart
	if isStart == nil {
		isStart = func(m agent.Message) bool { return m.Kind == agent.KindSaid || m.Kind == agent.KindSummary }
	}
	turnStart := make([]bool, len(r.Wire))
	for i, m := range r.Wire {
		_, user := m.(ai.UserMessage)
		turnStart[i] = user && slices.ContainsFunc(parts[i], isStart)
	}
	cut := FindCutPoint(r.Wire, turnStart, start, s.KeepRecentTokens)
	if cut.FirstKept == start {
		return nil, false
	}
	historyEnd := cut.FirstKept
	if cut.Split {
		historyEnd = cut.TurnStart
	}
	p := &Preparation{
		FirstKept:    cut.FirstKept,
		FirstKeptID:  idAt(r.IDs, cut.FirstKept),
		History:      r.Wire[start:historyEnd],
		Split:        cut.Split,
		Summarized:   slices.Concat(parts[start:cut.FirstKept]...),
		TokensBefore: before,
		Previous:     r.Previous,
	}
	if cut.Split {
		p.TurnPrefix = r.Wire[cut.TurnStart:cut.FirstKept]
	}
	if r.Reason == agent.CompactThreshold {
		c := agent.Compaction{FirstKept: p.FirstKeptID}
		if r.Previous != nil {
			c.Summary = r.Previous.Summary
		}
		if after, err := TokensAfter(r, c); err != nil || ShouldCompact(after, window, s) {
			return nil, false
		}
	}
	return p, true
}

// inEstimates is tokens as the estimates of the messages of r count them,
// the context of r being before by the usage of its last answer. The
// messages may take more than their estimates: an app adds to them as they
// are sent (agent.Config.TransformContext), and each model counts its own
// way.
func inEstimates(tokens, before int64, r agent.CompactRequest) int64 {
	measured := before - ai.EstimateContext(ai.Context{SystemPrompt: r.SystemPrompt, Tools: r.Tools})
	var estimated int64
	for _, m := range r.Wire {
		estimated += ai.EstimateTokens(m)
	}
	if measured <= estimated {
		return tokens
	}
	return tokens * estimated / measured
}

// partsOf are the log messages of each message of r.Wire.
func partsOf(r agent.CompactRequest) [][]agent.Message {
	byID := make(map[string]int, len(r.Messages))
	for i, m := range r.Messages {
		byID[m.ID] = i
	}
	out := make([][]agent.Message, len(r.Wire))
	for i, m := range r.Wire {
		id := idAt(r.IDs, i)
		ids := []string{id}
		if _, user := m.(ai.UserMessage); user && r.Sends[id] != nil {
			ids = r.Sends[id]
		}
		for _, id := range ids {
			if j, ok := byID[id]; ok && id != "" {
				out[i] = append(out[i], r.Messages[j])
			}
		}
	}
	return out
}

func idAt(ids []string, i int) string {
	if i < len(ids) {
		return ids[i]
	}
	return ""
}

// TokensAfter is an estimate of the context of r once c is applied to it:
// agent.ErrNoFirstKept when r does not have the message c keeps it from.
func TokensAfter(r agent.CompactRequest, c agent.Compaction) (int64, error) {
	wire, _, ok := agent.ApplyCompaction(r.Wire, r.IDs, "", c)
	if !ok {
		return 0, agent.ErrNoFirstKept
	}
	return ai.EstimateContext(ai.Context{SystemPrompt: r.SystemPrompt, Messages: wire, Tools: r.Tools}), nil
}

// Compact summarizes what p prepared with the model m. A split turn's
// start is summarized apart and appended. On an error, the Compaction's
// Usage is what the requests used.
func Compact(ctx context.Context, p *Preparation, m ai.Model, stream StreamFunc, o ai.Options, h Hooks) (agent.Compaction, error) {
	c := agent.Compaction{FirstKept: p.FirstKeptID, TokensBefore: p.TokensBefore, Model: m}
	o.Uncached = true
	var prev string
	if p.Previous != nil {
		prev, c.Details = p.Previous.Summary, p.Previous.Details
	}
	ask := func(label, prompt string) (string, error) {
		msg, err := complete(ctx, stream, m, ai.Context{SystemPrompt: systemPrompt, Messages: []ai.Message{ai.UserText(prompt)}}, o)
		c.Usage = addUsage(c.Usage, msg.Usage)
		if err := failure(msg, err); err != nil {
			return "", fmt.Errorf("compaction: %s failed: %w", label, err)
		}
		return msg.Text(), nil
	}
	history := func() (string, error) {
		prompt := "<conversation>\n" + Serialize(p.History) + "\n</conversation>\n\n"
		if prev == "" {
			return ask("summarization", prompt+summaryPrompt+focus(h.CustomInstructions))
		}
		return ask("summarization", prompt+"<previous-summary>\n"+prev+"\n</previous-summary>\n\n"+updatePrompt+focus(h.CustomInstructions))
	}
	var summary string
	var err error
	if p.Split && len(p.TurnPrefix) > 0 {
		summary = cmp.Or(prev, "No prior history.")
		if len(p.History) > 0 {
			if summary, err = history(); err != nil {
				return c, err
			}
		}
		prefix, err := ask("turn prefix summarization", "# Conversation\n"+Serialize(p.TurnPrefix)+"\n\n# Instructions\n"+turnPrefixPrompt+focus(h.CustomInstructions))
		if err != nil {
			return c, err
		}
		summary += "\n\n---\n\n**Turn Context (split turn):**\n\n" + prefix
	} else if summary, err = history(); err != nil {
		return c, err
	}
	if h.Details != nil {
		var appendix string
		c.Details, appendix = h.Details(c.Details, p.Summarized)
		summary += appendix
	}
	c.Summary = summary
	return c, nil
}

// complete is the answer of a request, whole.
func complete(ctx context.Context, stream StreamFunc, m ai.Model, c ai.Context, o ai.Options) (ai.AssistantMessage, error) {
	for ev := range stream(ctx, m, c, o) {
		switch ev := ev.(type) {
		case ai.DoneEvent:
			return ev.Message, nil
		case ai.ErrorEvent:
			return ev.Error, ev.Err
		}
	}
	return ai.AssistantMessage{}, errors.New("the answer ended without its last event")
}

// failure is why a summary answer must not be kept, or nil.
func failure(msg ai.AssistantMessage, err error) error {
	switch {
	case err != nil:
		return err
	case msg.StopReason == ai.StopReasonError || msg.StopReason == ai.StopReasonAborted:
		return errors.New(cmp.Or(msg.ErrorMessage, "unknown error"))
	case msg.StopReason == ai.StopReasonLength:
		return ErrIncomplete
	case msg.StopReason == ai.StopReasonRefused:
		return ErrRefused
	case len(msg.ToolCalls()) > 0:
		return ErrToolCall
	}
	return nil
}

func addUsage(a, b ai.Usage) ai.Usage {
	return ai.Usage{
		Input:       a.Input + b.Input,
		Output:      a.Output + b.Output,
		CacheRead:   a.CacheRead + b.CacheRead,
		CacheWrite:  a.CacheWrite + b.CacheWrite,
		TotalTokens: a.TotalTokens + b.TotalTokens,
	}
}
