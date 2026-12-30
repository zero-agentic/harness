package agent

import (
	"errors"
	"slices"
	"time"

	"github.com/zero-agentic/harness/ai"
)

var errNoEnd = errors.New("agent: the answer ended without its last event")

// sent is the user message of a send: its id on the wire, and the ids of the
// log messages Compose made it of.
type sent struct {
	id    string
	parts []string
}

// modelRequest is what goes to the model.
type modelRequest struct {
	model   ai.Model
	context ai.Context
	options ai.Options
}

// outcome is what the last event of an answer says; counted says its usage
// was told already.
type outcome struct {
	msg     ai.AssistantMessage
	err     error
	counted bool
}

// compose adds the user message of the next request to the wire: first,
// then the messages that wait (the tail), then the steering messages.
func (r *run) compose(first []Message) sent {
	a := r.a
	a.mu.Lock()
	var parts, added []Message
	for _, m := range first {
		if _, ok := a.byID[m.ID]; m.ID != "" && ok {
			parts = append(parts, m)
			continue
		}
		m = a.record(m)
		parts, added = append(parts, m), append(added, m)
	}
	parts = append(parts, a.tail...)
	a.tail = nil
	for _, m := range a.steering.Drain() {
		m = a.record(m)
		parts, added = append(parts, m), append(added, m)
	}
	a.mu.Unlock()
	for _, m := range added {
		a.emit(MessageAdded{Message: m})
	}

	compose := a.cfg.Compose
	if compose == nil {
		compose = join
	}
	user := compose(slices.Clone(parts))
	s := sent{parts: make([]string, len(parts))}
	for i, p := range parts {
		s.parts[i] = p.ID
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if len(parts) > 0 {
		s.id = parts[0].ID
	} else {
		s.id = a.nextID()
	}
	a.wire = append(a.wire, user)
	a.ids = append(a.ids, s.id)
	a.sends[s.id] = s.parts
	return s
}

// prepareRequest asks PrepareRequest; only are the messages it gave for
// this request alone, nil for the wire's.
func (r *run) prepareRequest() (only []ai.Message, err error) {
	a := r.a
	if a.cfg.PrepareRequest == nil {
		return nil, nil
	}
	u, err := a.cfg.PrepareRequest(r.ctx, PrepareRequestContext{Context: a.context(), Model: a.Model(), ThinkingLevel: a.thinkingLevel()})
	if err != nil || u == nil {
		return nil, err
	}
	a.update(u.Context, u.Model, u.ThinkingLevel)
	if u.Context != nil {
		only = u.Context.Messages
	}
	return only, nil
}

// request clears old results and builds the request, which TurnStart
// announces.
func (r *run) request(s sent, only []ai.Message) modelRequest {
	a := r.a
	a.mu.Lock()
	q := modelRequest{model: a.model, options: a.options()}
	cleared := a.marked(func() { ai.ClearOld(q.model, a.wire, a.cfg.Learned) })
	q.context = ai.Context{SystemPrompt: a.system, Messages: slices.Clone(a.wire), Tools: a.offered()}
	a.mu.Unlock()
	if only != nil {
		q.context.Messages = slices.Clone(only)
	}
	q.context.Messages = r.transformed(q.context.Messages)
	if len(cleared) > 0 {
		a.emit(Cleared{IDs: cleared})
	}
	a.emit(TurnStart{ID: s.id, Parts: s.parts})
	return q
}

func (r *run) transformed(messages []ai.Message) []ai.Message {
	if r.a.cfg.TransformContext == nil {
		return messages
	}
	return r.a.cfg.TransformContext(r.ctx, messages)
}

// ask makes the request. When the model could not read it for its length,
// or the end of the window cut its answer off, it goes once more after a
// compaction made room.
func (r *run) ask(q modelRequest) outcome {
	e := r.stream(q)
	if !overflowed(e, q.model) || r.ctx.Err() != nil {
		return e
	}
	r.spent(q.model, &e)
	if compacted, _ := r.compact(CompactOverflow); !compacted || r.ctx.Err() != nil {
		return e
	}
	r.a.mu.Lock()
	wire := slices.Clone(r.a.wire)
	r.a.mu.Unlock()
	q.context.Messages = r.transformed(wire)
	return r.stream(q)
}

// join adds the answer to the conversation, unless it failed or the model
// declined without a word, and tells what it used.
func (r *run) join(m ai.Model, e *outcome) bool {
	joined := e.err == nil && (len(e.msg.Content) > 0 || e.msg.StopReason != ai.StopReasonRefused)
	if joined {
		r.a.mu.Lock()
		added := r.a.record(Message{Kind: KindAssistant, Message: e.msg})
		r.a.mu.Unlock()
		r.a.emit(MessageAdded{Message: added})
	}
	r.spent(m, e)
	return joined
}

// spent tells once that a request to m ended (TurnEnd), when it worked or
// used tokens.
func (r *run) spent(m ai.Model, e *outcome) {
	if e.counted || e.err != nil && e.msg.Usage == (ai.Usage{}) {
		return
	}
	e.counted = true
	r.a.emit(TurnEnd{Message: e.msg, Err: e.err, Model: m})
}

// overflowed reports whether the model could not read the conversation: an
// error that says so, or an answer of nothing that its input filled; or had
// no room left to answer it whole.
func overflowed(e outcome, m ai.Model) bool {
	return errors.Is(e.err, ai.ErrOverflow) || e.err == nil && ai.CutByWindow(e.msg, m) ||
		ai.IsContextOverflow(e.msg, m.ContextWindow) && (e.err != nil || len(e.msg.Content) == 0)
}

// retries is how often an answer that broke off is asked for again, and
// retryWait the first wait before it.
const retries = 2

var retryWait = time.Second

// stream makes the request and reads its answer. An answer that broke off
// after it began, with an error that may pass, is asked for again.
func (r *run) stream(q modelRequest) outcome {
	wait := retryWait
	for try := 0; ; try++ {
		e, began := r.streamOnce(q)
		if e.err == nil || !began || try == retries || r.ctx.Err() != nil || !transient(e.err) {
			return e
		}
		if e.msg.Usage != (ai.Usage{}) {
			r.spent(q.model, &e)
		}
		select {
		case <-r.ctx.Done():
			return e
		case <-time.After(wait):
		}
		wait *= 3
	}
}

// transient reports whether err may pass when the request goes again.
func transient(err error) bool {
	return errors.Is(err, ai.ErrUnreachable) || errors.Is(err, ai.ErrServer) || errors.Is(err, ai.ErrRate)
}

// streamOnce makes the request once; began says the answer began.
func (r *run) streamOnce(q modelRequest) (e outcome, began bool) {
	a := r.a
	e.err = errNoEnd
	for ev := range a.cfg.Stream(r.ctx, q.model, q.context, q.options) {
		switch ev := ev.(type) {
		case ai.StartEvent:
			began = true
			a.emit(MessageStart{Partial: ev.Partial})
			continue
		case ai.DoneEvent:
			e = outcome{msg: ev.Message}
		case ai.ErrorEvent:
			e = outcome{msg: ev.Error, err: ev.Err}
		default:
			a.emit(MessageUpdate{Partial: ai.PartialOf(ev), Event: ev})
			continue
		}
		break
	}
	if !began {
		a.emit(MessageStart{Partial: e.msg})
	}
	msg := e.msg
	a.emit(MessageEnd{Message: e.msg, replace: &msg})
	e.msg = msg
	return e, began
}
