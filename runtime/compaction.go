package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/compaction"
	"github.com/zero-agentic/harness/extensions"
	"github.com/zero-agentic/harness/session"
)

// Compacting is a summary being written.
type Compacting struct {
	Reason  agent.CompactReason
	Started time.Time
}

// Compaction is a summary of the start of a conversation.
type Compaction struct {
	At     time.Time
	Reason agent.CompactReason
	// TokensBefore is the context it summarized.
	TokensBefore int64
	// Cost and Tokens are what its requests used, as Status counts them.
	Cost   float64
	Tokens int64
}

// Compact makes the conversation's next request, in the stretch that runs
// or the next one, summarize the start of the conversation first, whatever
// its size (agent.CompactManual). It returns at once: the functions of o
// are called on the stretch's goroutine, OnError with ErrNothingToCompact
// or ErrCompactCancelled when there is no summary.
func (s *AgentSession[A]) Compact(o extensions.CompactOptions) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, o)
	// Read back from its file, it has no agent: the one loaded for the next
	// stretch compacts.
	if s.agent != nil {
		s.agent.CompactNext()
	}
}

// summary is a compaction until the agent applied it: asked are the calls of
// Compact it answers, made says an extension made it.
type summary struct {
	asked []extensions.CompactOptions
	made  bool
}

// compact is the agent's Config.Compact: the summary compaction.Prepare
// decides on, shown in the status while it is written.
func (s *AgentSession[A]) compact(ctx context.Context, r agent.CompactRequest) (*agent.Compaction, error) {
	s.summary = summary{}
	if r.Reason == agent.CompactManual {
		s.mu.Lock()
		s.summary.asked, s.asked = s.asked, nil
		s.mu.Unlock()
	}
	hooks := s.compactionHooks()
	for _, o := range s.summary.asked {
		if o.CustomInstructions != "" {
			hooks.CustomInstructions = strings.TrimPrefix(hooks.CustomInstructions+"\n"+o.CustomInstructions, "\n")
		}
	}
	p, ok := compaction.Prepare(r, s.compactionSettings(r.Model), hooks)
	if !ok {
		s.answerAsked(nil, ErrNothingToCompact)
		return nil, nil
	}
	s.Update(func(st *Status[A]) {
		st.Compacting, st.CompactFailed, st.CompactFailedAt = &Compacting{Reason: r.Reason, Started: time.Now()}, "", time.Time{}
	})
	c, err := s.summarize(ctx, r, p, hooks)
	var after int64
	if err == nil {
		after, err = compaction.TokensAfter(r, c)
	}
	s.countSummary(c, err)
	if err != nil {
		s.notCompacted(ctx, r.Reason, err)
		if errors.Is(err, ErrCompactCancelled) {
			return nil, nil
		}
		return &c, err
	}
	s.Update(func(st *Status[A]) { st.Compacting, st.Context.Tokens, st.Context.Estimated = nil, after, true })
	return &c, nil
}

// compactionHooks are Options.Compaction with the custom instructions of
// the latest stretch.
func (s *AgentSession[A]) compactionHooks() compaction.Hooks {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.o.Compaction
	h.CustomInstructions = s.instructions
	return h
}

// compactionSettings are the app's settings for m, or the default ones.
func (s *AgentSession[A]) compactionSettings(m ai.Model) compaction.Settings {
	if s.o.CompactionSettings == nil {
		return compaction.DefaultSettings(int64(m.ContextWindow))
	}
	return s.o.CompactionSettings(m)
}

// answerAsked tells who asked for the summary (Compact) how it went.
func (s *AgentSession[A]) answerAsked(c *agent.Compaction, err error) {
	for _, o := range s.summary.asked {
		switch {
		case err != nil && o.OnError != nil:
			o.OnError(err)
		case err == nil && o.OnComplete != nil:
			o.OnComplete(*c)
		}
	}
}

// summarize is the summary a session_before_compact handler makes, else the
// model's; ErrCompactCancelled when a handler wants none.
func (s *AgentSession[A]) summarize(ctx context.Context, r agent.CompactRequest, p *compaction.Preparation, hooks compaction.Hooks) (agent.Compaction, error) {
	res := s.running().r.EmitSessionBeforeCompact(extensions.SessionBeforeCompactEvent{Request: r, FirstKept: p.FirstKeptID, TokensBefore: p.TokensBefore,
		CustomInstructions: hooks.CustomInstructions, WillRetry: r.Reason == agent.CompactOverflow})
	switch {
	case ctx.Err() != nil:
		return agent.Compaction{}, context.Cause(ctx)
	case res != nil && res.Cancel:
		return agent.Compaction{}, ErrCompactCancelled
	case res != nil && res.Compaction != nil:
		s.summary.made = true
		c := *res.Compaction
		c.FirstKept, c.TokensBefore = cmp.Or(c.FirstKept, p.FirstKeptID), p.TokensBefore
		if c.Model.ID == "" {
			c.Model = r.Model
		}
		return c, nil
	}
	return compaction.Compact(ctx, p, r.Model, s.o.Stream, r.Options, hooks)
}

// countSummary counts what c used as a turn's usage, also when it failed
// with err.
func (s *AgentSession[A]) countSummary(c agent.Compaction, err error) {
	if c.Usage == (ai.Usage{}) {
		return
	}
	now := time.Now()
	s.o.Usage.Add(now, c.Model, c.Usage)
	if err != nil {
		// Not applied, so no compaction entry keeps its usage.
		s.mu.Lock()
		s.writeLocked(session.UsageEntry(c.Model, c.Usage))
		s.mu.Unlock()
	}
	s.Update(func(st *Status[A]) {
		st.Tokens += tokensOf(c.Usage)
		if cost, ok := ai.CalculateCost(c.Model, now, c.Usage); ok {
			st.Cost += cost
		}
	})
}

// notCompacted ends a summary that failed with err, or that was stopped or
// cancelled, which is no failure to show.
func (s *AgentSession[A]) notCompacted(ctx context.Context, reason agent.CompactReason, err error) {
	e := extensions.SessionCompactFailedEvent{Reason: reason, Aborted: ctx.Err() != nil || errors.Is(err, ErrCompactCancelled),
		WillRetry: reason == agent.CompactOverflow, FromExtension: s.summary.made}
	if !e.Aborted {
		e.ErrorMessage = err.Error()
	}
	s.Update(func(st *Status[A]) {
		st.Compacting = nil
		if !e.Aborted {
			st.CompactFailed, st.CompactFailedAt = e.ErrorMessage, time.Now()
		}
	})
	s.running().r.Emit(e)
	s.answerAsked(nil, err)
}

// compacted adds a compaction the agent applied to the status's list, and
// tells the extensions and who asked for it.
func (s *AgentSession[A]) compacted(e agent.Compacted) {
	c := e.Compaction
	cost, _ := ai.CalculateCost(c.Model, e.Message.At, c.Usage)
	s.Update(func(st *Status[A]) {
		st.Compactions = append(slices.Clip(st.Compactions), Compaction{At: e.Message.At, Reason: e.Reason,
			TokensBefore: c.TokensBefore, Cost: cost, Tokens: tokensOf(c.Usage)})
	})
	s.running().r.Emit(extensions.SessionCompactEvent{Compaction: c, FromExtension: s.summary.made, Reason: e.Reason,
		WillRetry: e.Reason == agent.CompactOverflow})
	s.answerAsked(&c, nil)
}

func tokensOf(u ai.Usage) int64 { return u.Input + u.Output + u.CacheRead + u.CacheWrite }

// scrubJSON is raw with f applied to each of its strings; raw as it is
// when it is not JSON.
func scrubJSON(raw json.RawMessage, f func(string) string) json.RawMessage {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return raw
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case string:
			return f(v)
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		case map[string]any:
			for k := range v {
				v[k] = walk(v[k])
			}
		}
		return v
	}
	b, err := ai.Marshal(walk(v))
	if err != nil {
		return raw
	}
	return b
}
