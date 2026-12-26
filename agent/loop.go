package agent

import (
	"context"
	"errors"
	"slices"

	"github.com/zero-agentic/harness/ai"
)

// run is one Run. last is the turn that ended last, nil before the first;
// from is where the Run's messages begin in the log.
type run struct {
	a       *Agent
	ctx     context.Context
	from    int
	last    *AgentTurnContext
	results []ai.ToolResultMessage
}

// next says what follows a turn that did not end the Run.
type next struct {
	calls      bool // its calls want another request
	terminated bool // every result said Terminate
	action     TurnAction
}

func (r *run) loop(first []Message) End {
	if err := r.a.keyFor(r.ctx); err != nil {
		return End{Reason: Failed, Err: err}
	}
	for {
		if end := r.prepareTurn(); end != nil {
			return *end
		}
		n, end := r.turn(first)
		if end != nil {
			return *end
		}
		first = nil
		if n.action == ActionEnd {
			return End{Reason: Idle}
		}
		if n.calls || r.steered() {
			continue
		}
		if ms := r.takeFollowUps(); len(ms) > 0 {
			r.a.appendTail(ms, KindSaid)
			continue
		}
		if n.action == ActionContinue {
			continue
		}
		if end := r.aborted(); end != nil {
			return *end
		}
		if n.terminated {
			return End{Reason: Terminated}
		}
		return End{Reason: Idle}
	}
}

// prepareTurn asks PrepareNextTurn, after the first turn, and compacts the
// conversation when it has to be. It returns how the Run ends, nil to go on.
func (r *run) prepareTurn() *End {
	a := r.a
	if r.last != nil && a.cfg.PrepareNextTurn != nil {
		u, err := a.cfg.PrepareNextTurn(r.ctx, *r.last)
		if err != nil {
			return &End{Reason: Failed, Err: err}
		}
		if u != nil {
			a.update(u.Context, u.Model, u.ThinkingLevel)
			a.appendTail(u.Messages, KindCustom)
		}
	}
	if end := r.aborted(); end != nil {
		return end
	}
	if _, err := r.compact(a.compactReason()); errors.Is(err, ai.ErrOverflow) {
		return &End{Reason: Failed, Err: err}
	}
	return r.aborted()
}

// turn makes one request, runs the calls of its answer and asks FinishTurn.
func (r *run) turn(first []Message) (next, *End) {
	sent := r.compose(first)
	only, err := r.prepareRequest()
	if err != nil {
		return next{}, r.failed(err)
	}
	q := r.request(sent, only)
	e := r.ask(q)
	joined := r.join(q.model, &e)
	r.results = nil
	if end := r.requestEnd(e); end != nil {
		if joined {
			for _, c := range e.msg.ToolCalls() {
				r.answer(c, toolError("no_result", "No result provided"))
			}
		}
		r.finishTurn(e)
		return next{}, end
	}
	var n next
	if calls := e.msg.ToolCalls(); len(calls) > 0 {
		if e.msg.StopReason == ai.StopReasonLength {
			r.truncated(calls)
		} else {
			n.terminated = r.answerCalls(e.msg, calls)
		}
		n.calls = !n.terminated
	}
	n.action = r.finishTurn(e)
	return n, nil
}

// finishTurn asks FinishTurn about the turn e ended.
func (r *run) finishTurn(e outcome) TurnAction {
	r.last = &AgentTurnContext{Message: e.msg, Err: e.err, ToolResults: r.results, Context: r.a.context(), NewMessages: r.newMessages()}
	if r.a.cfg.FinishTurn == nil {
		return ""
	}
	d := r.a.cfg.FinishTurn(r.ctx, *r.last)
	if d == nil {
		return ""
	}
	return d.Action
}

// requestEnd is how the Run ends after a request, nil to go on.
func (r *run) requestEnd(e outcome) *End {
	switch {
	case e.err != nil:
		return r.failed(e.err)
	case e.msg.StopReason == ai.StopReasonRefused:
		return &End{Reason: Refused}
	}
	return nil
}

// failed is the end of a Run that err stopped: Aborted once the context is
// done.
func (r *run) failed(err error) *End {
	if end := r.aborted(); end != nil {
		return end
	}
	return &End{Reason: Failed, Err: err}
}

// aborted is the end of a Run whose context is done, nil while it is not.
func (r *run) aborted() *End {
	if r.ctx.Err() == nil {
		return nil
	}
	return &End{Reason: Aborted, Err: context.Cause(r.ctx)}
}

// newMessages are the messages the Run added to the log.
func (r *run) newMessages() []Message {
	r.a.mu.Lock()
	defer r.a.mu.Unlock()
	return slices.Clone(r.a.log[r.from:])
}

// steered reports whether steering messages wait.
func (r *run) steered() bool {
	r.a.mu.Lock()
	defer r.a.mu.Unlock()
	return r.a.steering.HasItems()
}

func (r *run) takeFollowUps() []Message {
	r.a.mu.Lock()
	defer r.a.mu.Unlock()
	return r.a.followUp.Drain()
}
