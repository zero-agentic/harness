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
// Options.Streamed: at once when now says so, else once streamEvery
// passed since the last time. The status does not change.
func (s *AgentSession[A]) stream(m *ai.AssistantMessage, now bool) {
	s.mu.Lock()
	if m != nil {
		c := *m
		c.Content = slices.Clone(m.Content)
		m = &c
	}
	s.streaming = m
	if s.o.Streamed == nil {
		s.mu.Unlock()
		return
	}
	if !now {
		if s.due != nil {
			s.mu.Unlock()
			return
		}
		if wait := streamEvery - time.Since(s.streamedAt); wait > 0 {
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
			return
		}
	}
	if s.due != nil {
		s.due.Stop()
		s.due = nil
	}
	s.streamedAt = time.Now()
	s.mu.Unlock()
	s.o.Streamed()
}
