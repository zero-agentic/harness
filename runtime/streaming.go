package runtime

import (
	"slices"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// Streaming returns the model's answer as far as it came, while it streams
// in.
func (s *AgentSession[A]) Streaming() (ai.AssistantMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streaming == nil {
		return ai.AssistantMessage{}, false
	}
	return *s.streaming, true
}

// streamEvery is the least time between two calls of Options.Streamed
// while an answer streams.
const streamEvery = 50 * time.Millisecond

// stream makes m, nil for none, the answer that streams in, and tells
// Options.Streamed at once. The status does not change.
func (s *AgentSession[A]) stream(m *ai.AssistantMessage) {
	s.mu.Lock()
	s.streaming = copyOf(m)
	s.tellStreamed()
}

// streamSoon is stream that tells Options.Streamed once streamEvery passed
// since the last time.
func (s *AgentSession[A]) streamSoon(m *ai.AssistantMessage) {
	s.mu.Lock()
	s.streaming = copyOf(m)
	wait := streamEvery - time.Since(s.streamedAt)
	if s.o.Streamed == nil || s.due != nil {
		s.mu.Unlock()
		return
	}
	if wait <= 0 {
		s.tellStreamed()
		return
	}
	var t *time.Timer
	t = time.AfterFunc(wait, func() {
		s.mu.Lock()
		if s.due == t {
			s.due = nil
		}
		s.streamedAt = time.Now()
		s.mu.Unlock()
		s.o.Streamed()
	})
	s.due = t
	s.mu.Unlock()
}

// copyOf is m with content of its own.
func copyOf(m *ai.AssistantMessage) *ai.AssistantMessage {
	if m == nil {
		return nil
	}
	c := *m
	c.Content = slices.Clone(m.Content)
	return &c
}

// tellStreamed tells Options.Streamed, in place of the call that is due.
// The caller holds s.mu, which it unlocks.
func (s *AgentSession[A]) tellStreamed() {
	if s.o.Streamed == nil {
		s.mu.Unlock()
		return
	}
	if s.due != nil {
		s.due.Stop()
		s.due = nil
	}
	s.streamedAt = time.Now()
	s.mu.Unlock()
	s.o.Streamed()
}
