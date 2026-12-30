package agent

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// seen keeps the id counter ahead of id. The caller holds a.mu.
func (a *Agent) seen(id string) {
	if n, ok := strings.CutPrefix(id, "m"); ok {
		if i, err := strconv.Atoi(n); err == nil && i > a.seq {
			a.seq = i
		}
	}
}

// nextID is the next id of a message. The caller holds a.mu.
func (a *Agent) nextID() string {
	a.seq++
	return "m" + strconv.Itoa(a.seq)
}

// given gives m the id and the time it lacks. The caller holds a.mu.
func (a *Agent) given(m Message) Message {
	if m.ID == "" {
		m.ID = a.nextID()
	} else {
		a.seen(m.ID)
	}
	if m.At.IsZero() {
		m.At = time.Now()
	}
	return m
}

// record adds m to the log, and to the wire when it is a message of the
// model (an assistant turn or a tool result). The caller holds a.mu.
func (a *Agent) record(m Message) Message {
	m = a.given(m)
	model := m.Kind == KindAssistant || m.Kind == KindToolResult
	if !model && m.Message == nil {
		m.Message = ai.UserMessage{}
	}
	a.byID[m.ID] = len(a.log)
	a.log = append(a.log, m)
	if model {
		a.wire = append(a.wire, m.Message)
		a.ids = append(a.ids, m.ID)
	}
	return m
}

// unsent returns the parts a restored conversation had not sent: the
// messages of the log after the wire's last assistant or tool message, but
// a summary, which the wire holds already. When the wire ends at a user
// message those were sent with it.
func (a *Agent) unsent() []Message {
	last := len(a.wire) - 1
	if last < 0 {
		return nil
	}
	if _, user := a.wire[last].(ai.UserMessage); user {
		return nil
	}
	i, ok := a.byID[a.ids[last]]
	if !ok {
		return nil
	}
	var out []Message
	for _, m := range a.log[i+1:] {
		if m.Kind != KindAssistant && m.Kind != KindToolResult && m.Kind != KindSummary {
			out = append(out, m)
		}
	}
	return out
}

// marked runs f, which may set Cleared on the wire's messages and free the
// bytes of their pictures, and writes what it changed back to the log. It
// returns the ids newly cleared. The caller holds a.mu.
func (a *Agent) marked(f func()) (ids []string) {
	before := slices.Clone(a.wire)
	f()
	for i, w := range a.wire {
		if i >= len(before) {
			break
		}
		if cleared(w) && !cleared(before[i]) {
			ids = append(ids, a.ids[i])
		}
	}
	a.writeBack()
	return ids
}

// writeBack copies the marks of the wire to the log messages that have its
// ids, and frees the pictures that clearing freed.
func (a *Agent) writeBack() {
	for i, w := range a.wire {
		li, ok := a.byID[a.ids[i]]
		if !ok {
			continue
		}
		m := &a.log[li]
		if r, ok := w.(ai.ToolResultMessage); ok {
			m.Message = r
			continue
		}
		w, user := w.(ai.UserMessage)
		if !user {
			continue
		}
		if u, ok := m.Message.(ai.UserMessage); ok {
			u.Cleared = w.Cleared
			m.Message = u
		}
		if !w.Cleared {
			continue
		}
		for _, id := range a.sends[a.ids[i]] {
			if pi, ok := a.byID[id]; ok {
				a.log[pi].Message = withoutBytes(a.log[pi].Message)
			}
		}
	}
}

// withoutBytes is a message of the person's without the bytes of its
// pictures, as ai leaves the pictures of what it cleared: their number
// stays.
func withoutBytes(m ai.Message) ai.Message {
	u, ok := m.(ai.UserMessage)
	if !ok || !slices.ContainsFunc(u.Content, func(c ai.Content) bool { im, ok := c.(ai.ImageContent); return ok && im.Data != nil }) {
		return m
	}
	u.Content = slices.Clone(u.Content)
	for i, c := range u.Content {
		if im, ok := c.(ai.ImageContent); ok {
			u.Content[i] = ai.ImageContent{MimeType: im.MimeType}
		}
	}
	return u
}

// emit delivers e to the subscribers, one at a time, without the lock.
func (a *Agent) emit(e Event) {
	a.mu.Lock()
	subs := slices.Clone(a.subs)
	a.mu.Unlock()
	for _, s := range subs {
		if !s.off.Load() {
			s.f(e)
		}
	}
}

// join is Config.Compose's default.
func join(parts []Message) ai.UserMessage {
	var texts []string
	var images []ai.ImageContent
	for _, p := range parts {
		if text := p.Text(); text != "" {
			texts = append(texts, text)
		}
		images = append(images, p.Images()...)
	}
	return ai.UserText(strings.Join(texts, "\n\n"), images...)
}

// keyFor asks Config.Key for the API key, until SetModel gave one.
func (a *Agent) keyFor(ctx context.Context) error {
	a.mu.Lock()
	keyed := a.keyed
	a.mu.Unlock()
	if a.cfg.Key == nil || keyed {
		return nil
	}
	key, err := a.cfg.Key(ctx)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.keyed {
		a.key = key
	}
	return nil
}

// options are the options of the next request. The caller holds a.mu.
func (a *Agent) options() ai.Options {
	return ai.Options{APIKey: a.key, SessionID: a.session, Learned: a.cfg.Learned, Thinking: a.thinking}
}

// offered are the tools as the model is offered them. The caller holds a.mu.
func (a *Agent) offered() []ai.Tool {
	var out []ai.Tool
	for _, t := range a.tools {
		out = append(out, t.Tool)
	}
	return out
}

// context is the agent's context now.
func (a *Agent) context() AgentContext {
	a.mu.Lock()
	defer a.mu.Unlock()
	return AgentContext{SystemPrompt: a.system, Messages: slices.Clone(a.wire), Tools: slices.Clone(a.tools)}
}

// update replaces what a hook set: the system prompt and the tools of c,
// the model (with the key it has) and the thinking level.
func (a *Agent) update(c *AgentContext, m *ai.Model, l *ai.ThinkingLevel) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c != nil {
		a.system, a.tools = c.SystemPrompt, slices.Clone(c.Tools)
	}
	if m != nil {
		a.model = *m
	}
	if l != nil {
		a.thinking = *l
	}
}

// appendTail adds messages to the log, to be sent with the next request;
// kind is the Kind of those that have none.
func (a *Agent) appendTail(ms []Message, kind Kind) []Message {
	if len(ms) == 0 {
		return nil
	}
	a.mu.Lock()
	added := make([]Message, len(ms))
	for i, m := range ms {
		if m.Kind == "" {
			m.Kind = kind
		}
		added[i] = a.record(m)
	}
	a.tail = append(a.tail, added...)
	a.mu.Unlock()
	for _, m := range added {
		a.emit(MessageAdded{Message: m})
	}
	return added
}
