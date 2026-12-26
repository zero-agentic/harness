package runtime

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/compaction"
	"github.com/zero-agentic/harness/extensions"
	"github.com/zero-agentic/harness/models"
	"github.com/zero-agentic/harness/session"
)

// Start runs the next stretch: the first of a new conversation, or, for one
// that ended, a stretch with no message, which goes on with what Open
// gives. ErrBusy while a stretch runs, ErrClosed once ctx is done.
func (s *AgentSession[A]) Start() error {
	s.mu.Lock()
	if !s.started {
		s.started = true
		ctx, cancel := context.WithCancel(s.ctx)
		s.cancel = cancel
		s.mu.Unlock()
		return s.launch(ctx, cancel)
	}
	if err := s.busyLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.claimLocked()
	s.mu.Unlock()
	return s.carryOn(Message{})
}

// Continue carries on a conversation that ended (Status.Continuable) with a
// message, from the person or from another (m.From), as Steer takes one:
// the model goes on from its conversation so far, with its model and
// limits, which count anew. A conversation read back from its file is
// loaded first. The stretch and the message are in the file before the
// status shows them.
func (s *AgentSession[A]) Continue(m Message) error {
	m.Text, m.Quotes = trimmed(m.Text, m.Quotes)
	if err := s.claimToContinue(m); err != nil {
		return err
	}
	return s.carryOn(m)
}

// carryOn writes the next stretch of a claimed conversation and its message
// to the file, then shows the stretch and runs it.
func (s *AgentSession[A]) carryOn(m Message) error {
	if err := s.load(); err != nil {
		s.mu.Lock()
		s.claimed = false
		s.changedLocked()
		s.mu.Unlock()
		return err
	}
	s.reopen(m.From)
	ctx, cancel := context.WithCancel(s.ctx)
	s.mu.Lock()
	s.claimed, s.closed, s.cancel = false, false, cancel
	if s.stopped {
		// Stopped while it was being taken.
		cancel()
	}
	if m.says() {
		s.queueLocked(m, session.QueueSteer)
	}
	s.beginStretchLocked(m)
	s.mu.Unlock()
	s.notify()
	return s.launch(ctx, cancel)
}

// claimToContinue claims a conversation that can be carried on, for a
// message that says something.
func (s *AgentSession[A]) claimToContinue(m Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.busyLocked(); err != nil {
		return err
	}
	switch {
	case !s.st.Continuable || s.req.Once:
		return ErrCannotContinue
	case !m.says():
		return ErrEmpty
	}
	s.claimLocked()
	return nil
}

// busyLocked is why no stretch can start now, or nil. The caller holds s.mu.
func (s *AgentSession[A]) busyLocked() error {
	switch {
	case s.ctx.Err() != nil:
		return ErrClosed
	case s.st.Running() || s.claimed:
		return ErrBusy
	}
	return nil
}

// claimLocked takes an ended conversation for its next stretch. The caller
// holds s.mu.
func (s *AgentSession[A]) claimLocked() {
	s.claimed, s.stopped, s.started = true, false, true
}

// beginStretchLocked shows the stretch that m begins. The caller holds s.mu.
func (s *AgentSession[A]) beginStretchLocked(m Message) {
	st, now := &s.st, time.Now()
	st.Worked += max(0, st.Ended.Sub(st.Resumed))
	st.Ended, st.End, st.Summary, st.Continuable = time.Time{}, Running, "", false
	st.Continues++
	st.Resumed = now
	st.Stretches = append(slices.Clip(st.Stretches), Stretch{Started: now, By: m.From, Opening: m.Text})
	s.base = base{steps: st.Steps, cost: st.Cost, tokens: st.Tokens}
	if s.h.Continue != nil {
		s.h.Continue(st)
	}
	s.changedLocked()
}

// launch runs the stretch on a goroutine; when there is none to run it on,
// the stretch ends stopped.
func (s *AgentSession[A]) launch(ctx context.Context, cancel context.CancelFunc) error {
	run := func() {
		defer cancel()
		end, summary := s.stretch(ctx)
		s.finish(end, summary)
	}
	if s.o.Go == nil {
		go run()
		return nil
	}
	if !s.o.Go(run) {
		cancel()
		s.finish(Stopped, "")
		return ErrClosed
	}
	return nil
}

// stretch runs a stretch to its end: what the app has for it, then its run,
// whose end the app may say more of.
func (s *AgentSession[A]) stretch(ctx context.Context) (End, string) {
	s.mu.Lock()
	last := s.st.Stretches[len(s.st.Stretches)-1]
	start := StretchStart{First: !s.begun, Fresh: s.fresh, Loaded: s.loaded, By: last.By}
	s.begun, s.fresh, s.loaded = true, false, nil
	switches, levels := s.switches, s.levels
	s.mu.Unlock()
	var sh StretchHooks
	if s.h.Stretch != nil {
		var err error
		if sh, err = s.h.Stretch(ctx, start); err != nil {
			return Error, err.Error()
		}
	}
	if sh.Config != nil {
		s.configure(*sh.Config, switches, levels)
	}
	end, summary, ran := s.run(ctx, sh, start.First, last.Opening)
	if sh.End == nil {
		return end, summary
	}
	return sh.End(ctx, end, summary, ran)
}

// configure makes c the conversation's, but for a model or a thinking level
// chosen since switches and levels were counted.
func (s *AgentSession[A]) configure(c Config, switches, levels int) {
	s.Update(func(st *Status[A]) {
		if s.switches != switches {
			c.Model = st.Config.Model
		}
		if s.levels != levels {
			c.Thinking = st.Config.Thinking
		}
		st.Config, st.Priced = c, s.resolve(c.Model).Cost != nil
	})
}

// run runs the stretch with its hooks: session_start, the file of a new
// conversation, before_agent_start, then the agent's runs until the session
// settles. It returns how the agent's last run ended, nil when none ran.
func (s *AgentSession[A]) run(ctx context.Context, sh StretchHooks, first bool, opening string) (End, string, *agent.End) {
	if err := s.takeKey(ctx); err != nil {
		switch {
		case ctx.Err() != nil:
			return Stopped, "", nil
		case errors.Is(err, models.ErrNoKey):
			return NoKey, "", nil
		}
		return Error, err.Error(), nil
	}
	rctx, abort := context.WithCancelCause(ctx)
	defer abort(nil)
	h := s.newHost(rctx, abort, sh)
	s.mu.Lock()
	s.host, s.instructions = h, sh.CompactionInstructions
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.host = nil
		s.mu.Unlock()
	}()

	reason := extensions.StartResume
	if first {
		reason = extensions.StartNew
	}
	h.r.Emit(extensions.SessionStartEvent{Reason: reason})
	if end, summary, cut := cutShort(ctx, rctx); cut {
		return end, summary, nil
	}
	if first {
		s.create(s.Status().Ref)
	}
	defer s.subscribe(h, sh.On)()
	before, err := h.start(opening)
	if err != nil {
		return Error, err.Error(), nil
	}
	if end, summary, cut := cutShort(ctx, rctx); cut {
		return end, summary, nil
	}
	s.equip(h)
	ran := s.runs(rctx, h, before)
	end, summary := s.endOf(ctx, ran)
	h.r.Emit(extensions.AgentSettledEvent{Aborted: ran.Reason == agent.Aborted})
	h.flushHeld()
	return end, summary, &ran
}

// takeKey asks for the key of the conversation's model. A model chosen
// meanwhile came with its own.
func (s *AgentSession[A]) takeKey(ctx context.Context) error {
	s.mu.Lock()
	model := s.st.Config.Model
	s.mu.Unlock()
	key, err := s.keyFor(ctx, model)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sameModel(s.st.Config.Model, model) {
		s.key = key
	}
	return nil
}

// equip gives the agent what the stretch's requests carry, and the messages
// that waited for the first of them.
func (s *AgentSession[A]) equip(h *stretchHost[A]) {
	s.mu.Lock()
	next := s.nextTurn
	s.nextTurn = nil
	h.a.SetModel(s.resolve(s.st.Config.Model), s.key)
	h.a.SetThinking(s.st.Config.Thinking)
	s.mu.Unlock()
	h.a.SetSystemPrompt(h.system)
	h.a.SetTools(h.tools())
	h.a.Append(next...)
}

// cutShort is how the stretch ends when an extension aborted it, or Stop
// did, before the agent ran.
func cutShort(ctx, rctx context.Context) (End, string, bool) {
	if rctx.Err() == nil {
		return Running, "", false
	}
	if c, ok := errors.AsType[EndCause](context.Cause(rctx)); ok && ctx.Err() == nil {
		return c.End, c.Summary, true
	}
	return Stopped, "", true
}

// runs runs the agent until the session settles: a
// run that ended normally with messages queued after its last poll goes on
// with another, and so does one that agent_before_settle continues. After
// an abort, a limit or an error nothing more runs. The last look at the
// queues and the closing of the conversation to new messages happen under
// one hold of the lock.
func (s *AgentSession[A]) runs(ctx context.Context, h *stretchHost[A], first []agent.Message) agent.End {
	a := h.a
	for {
		h.added = nil
		h.r.Emit(extensions.AgentStartEvent{})
		ran := a.Run(ctx, first...)
		first = nil
		normal := ctx.Err() == nil && (ran.Reason == agent.Idle || ran.Reason == agent.Terminated)
		s.mu.Lock()
		more := normal && a.HasQueuedMessages()
		if !more {
			s.closed = true
		}
		s.mu.Unlock()
		h.r.Emit(extensions.AgentEndEvent{Messages: h.added})
		if more {
			continue
		}
		if !normal {
			return ran
		}
		goOn := h.settle()
		if ctx.Err() != nil || !goOn && !a.HasQueuedMessages() {
			return ran
		}
		if !a.CanContinue() {
			if goOn {
				h.r.EmitError(extensions.ExtensionError{ExtensionPath: "<boundary>", Event: "agent_before_settle",
					Error: "agent_before_settle requested continuation without runnable model context"})
			}
			return ran
		}
		s.mu.Lock()
		s.closed = false
		s.mu.Unlock()
	}
}

// subscribe subscribes the stretch to the agent's events: the file, the
// status, the runner and the app, in that order. It returns what
// unsubscribes them.
func (s *AgentSession[A]) subscribe(h *stretchHost[A], app func(agent.Event)) func() {
	s.mu.Lock()
	tr := s.tr
	s.mu.Unlock()
	var on []func(agent.Event)
	if tr != nil {
		on = append(on, newRecorder(tr, s.h.Redact).on)
	}
	on = append(on, s.on, h.on)
	if app != nil {
		on = append(on, app)
	}
	cancels := make([]func(), len(on))
	for i, f := range on {
		cancels[i] = h.a.Subscribe(f)
	}
	return func() {
		for _, cancel := range cancels {
			cancel()
		}
	}
}

// on keeps the status in step with the agent: its usage, the answer that
// streams in, and the queued messages the model reads now.
func (s *AgentSession[A]) on(e agent.Event) {
	switch e := e.(type) {
	case agent.MessageAdded:
		s.taken(e.Message.ID)
	case agent.MessageStart:
		s.stream(&e.Partial)
	case agent.MessageUpdate:
		s.streamSoon(&e.Partial)
	case agent.MessageEnd:
		s.stream(nil)
	case agent.Compacted:
		s.compacted(e)
	case agent.TurnEnd:
		now := time.Now()
		s.o.Usage.Add(now, e.Model, e.Message.Usage)
		u := e.Message.Usage
		s.Update(func(st *Status[A]) {
			if cu, ok := compaction.ContextUsage(e.Message); ok {
				st.Context.Tokens, st.Context.Estimated = compaction.ContextTokens(cu), false
			}
			st.Tokens += tokensOf(u)
			if cost, ok := ai.CalculateCost(e.Model, now, u); ok {
				st.Cost += cost
			}
		})
	}
}

// endOf is how the stretch ends after the agent's run did. A Terminated run
// is Done, and an Idle one Failed, for End to say more. A run an extension
// aborted with an EndCause ends as the cause says, unless Stop came first.
func (s *AgentSession[A]) endOf(ctx context.Context, ran agent.End) (End, string) {
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	switch ran.Reason {
	case agent.Terminated:
		return Done, ""
	case agent.Aborted:
		if c, ok := errors.AsType[EndCause](ran.Err); ok && ctx.Err() == nil {
			return c.End, c.Summary
		}
		return Stopped, ""
	}
	if stopped {
		return Stopped, ""
	}
	switch ran.Reason {
	case agent.Refused:
		return Refused, ""
	case agent.Idle:
		return Failed, ""
	}
	if ctx.Err() != nil {
		return Stopped, ""
	}
	if ae, ok := errors.AsType[*ai.APIError](ran.Err); ok && ae.Status == http.StatusUnauthorized {
		return BadKey, ae.Message
	}
	return Error, ran.Err.Error()
}

// base is what the status counted as a stretch began.
type base struct {
	steps  int
	cost   float64
	tokens int64
}

// endStretchLocked shows the end of the stretch that ran. The caller holds
// s.mu.
func (s *AgentSession[A]) endStretchLocked(end End, summary string) {
	now := time.Now()
	s.st.End, s.st.Summary, s.st.Ended = end, summary, now
	s.st.Continuable = (s.st.Ref != "" || s.h.Local) && !s.req.Once
	// Status hands out copies: change a copy of the list.
	ss := slices.Clone(s.st.Stretches)
	if n := len(ss); n > 0 {
		x := &ss[n-1]
		x.Ended, x.End, x.Summary, x.Met = now, end, summary, s.st.Met
		x.Steps, x.Cost, x.Tokens = s.st.Steps-s.base.steps, s.st.Cost-s.base.cost, s.st.Tokens-s.base.tokens
	}
	s.st.Stretches = ss
	// The key is asked for again as the conversation goes on.
	s.key = ""
	if s.agent != nil {
		s.agent.DropKey()
	}
	s.changedLocked()
}
