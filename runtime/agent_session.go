package runtime

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/extensions"
	"github.com/zero-agentic/harness/session"
)

// AgentSession is one conversation: its stretches, the messages it was sent,
// its file, its model and its status. A is the app's part of the status.
type AgentSession[A any] struct {
	o   Options
	ctx context.Context // the parent of every stretch's
	req Request
	h   Hooks[A]

	mu      sync.Mutex
	st      Status[A]
	changed chan struct{}
	cancel  context.CancelFunc // the stretch's
	stopped bool
	started bool
	// claimed is set while Continue or Start takes an ended conversation for
	// its next stretch.
	claimed bool
	base    base
	// key is the API key of the model, for the stretch that runs; switches
	// and levels count the changes of the model and of the thinking level.
	key      string
	switches int
	levels   int
	// agent holds the conversation for its life: made with it, or as a
	// conversation read back from its file goes on, until when restored
	// says the conversation is in its file. fresh says the next stretch's
	// agent is new, and loaded are the messages it was loaded with. begun
	// says a stretch began.
	agent    *agent.Agent
	restored bool
	fresh    bool
	loaded   []agent.Message
	begun    bool
	// steering and followUp are the messages of Steer and FollowUp the
	// model has not read; returned are the
	// person's that a stretch that stopped gave back. closed says the
	// conversation takes no more messages until a stretch goes on.
	steering []agent.Message
	followUp []agent.Message
	returned []agent.Message
	closed   bool
	// session is the API's session id; path the file, tr the file open for
	// the stretch that runs.
	session string
	path    string
	tr      *session.Transcript
	// unfiled are the changes of Record made before the file, which it
	// gets once it is made.
	unfiled []session.Entry
	// streaming is the answer that streams in, if any; streamedAt is when
	// Streamed was last called, due the call it waits for.
	streaming  *ai.AssistantMessage
	streamedAt time.Time
	due        *time.Timer
	// asked are the calls of Compact no summary answered yet; summary is
	// the one being made, which only the stretch's goroutine reads;
	// instructions are the custom instructions of the latest stretch's
	// summaries.
	asked        []extensions.CompactOptions
	summary      summary
	instructions string
	// host is the extension runner of the stretch that runs; nextTurn are
	// the extensions' messages for the next stretch's first request.
	host     *stretchHost[A]
	nextTurn []agent.Message
}

// New makes a conversation about r, which Start runs. Its status shows it
// running from now on.
func New[A any](ctx context.Context, o Options, r Request, h Hooks[A], app A) *AgentSession[A] {
	now := time.Now()
	s := newSession(ctx, o, r, h)
	s.st = Status[A]{ID: r.ID, Task: r.Task, By: r.By, Config: r.Config, Priced: s.resolve(r.Config.Model).Cost != nil, Context: Context{Estimated: true},
		Started: now, Resumed: now, Stretches: []Stretch{{Started: now, By: r.By, Opening: r.Task}}, App: app}
	s.session = ai.NewSession()
	s.agent, s.fresh = s.newAgent(&agent.Snapshot{}), true
	return s
}

func newSession[A any](ctx context.Context, o Options, r Request, h Hooks[A]) *AgentSession[A] {
	return &AgentSession[A]{o: o, ctx: ctx, req: r, h: h, changed: make(chan struct{}), cancel: func() {}}
}

// Status returns the conversation's status.
func (s *AgentSession[A]) Status() Status[A] {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func (s *AgentSession[A]) statusLocked() Status[A] {
	st := s.st
	st.Steering, st.FollowUp, st.Returned = messagesOf(s.steering), messagesOf(s.followUp), messagesOf(s.returned)
	// Appends to the session's lists never show in a copy.
	st.Stretches = slices.Clip(st.Stretches)
	st.Switches = slices.Clip(st.Switches)
	st.Compactions = slices.Clip(st.Compactions)
	m := s.resolve(st.Config.Model)
	if st.Config.Thinking != "" {
		st.Thinking = ai.ClampThinkingLevel(m, st.Config.Thinking)
	}
	st.Context.Window = int64(m.ContextWindow)
	return st
}

// Update changes the status with fn, under the conversation's lock.
func (s *AgentSession[A]) Update(fn func(st *Status[A])) {
	s.mu.Lock()
	fn(&s.st)
	s.changedLocked()
	s.mu.Unlock()
	s.notify()
}

// Changed returns a channel that is closed at the next change of the
// status.
func (s *AgentSession[A]) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// Wait waits until the status changed since version (Status.Version), the
// conversation ended, or ctx is done, and returns the status then.
func (s *AgentSession[A]) Wait(ctx context.Context, version int) Status[A] {
	for {
		s.mu.Lock()
		st, ch := s.statusLocked(), s.changed
		s.mu.Unlock()
		if st.Version != version || !st.Running() {
			return st
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return s.Status()
		}
	}
}

// Busy reports whether a stretch runs, or is being started.
func (s *AgentSession[A]) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Running() || s.claimed
}

// SetRef makes ref what the conversation works as outside its file
// (Status.Ref): an extension sets it as it reaches that, at session_start.
// The first stretch's file is made with it.
func (s *AgentSession[A]) SetRef(ref string) {
	s.mu.Lock()
	changed := s.st.Ref != ref
	if changed {
		s.st.Ref = ref
		s.changedLocked()
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

// Path returns the conversation's file, empty while it has none.
func (s *AgentSession[A]) Path() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.path
}

// Stop ends the stretch that runs at once, cancelling a request in flight.
func (s *AgentSession[A]) Stop() {
	s.mu.Lock()
	s.stopped = true
	cancel := s.cancel
	s.mu.Unlock()
	cancel()
}

// changedLocked counts a change of the status and wakes Wait. The caller
// holds s.mu.
func (s *AgentSession[A]) changedLocked() {
	s.st.Version++
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *AgentSession[A]) notify() {
	if s.o.Notify != nil {
		s.o.Notify()
	}
}

func (s *AgentSession[A]) resolve(m ai.Model) ai.Model {
	if s.o.Resolve == nil {
		return m
	}
	return s.o.Resolve(m)
}

// keyFor returns the API key of m.
func (s *AgentSession[A]) keyFor(ctx context.Context, m ai.Model) (string, error) {
	if s.o.Key == nil {
		return "", nil
	}
	return s.o.Key(ctx, m)
}

// stretchKey is the agent's Config.Key: the key of the stretch that runs.
func (s *AgentSession[A]) stretchKey(context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.key, nil
}

// newAgent makes the conversation's agent, from snap. Its hooks are the
// runner's of the stretch that runs;
// both queues give all their messages at once.
func (s *AgentSession[A]) newAgent(snap *agent.Snapshot) *agent.Agent {
	c := agent.Config{
		Model:        s.resolve(s.st.Config.Model),
		Thinking:     s.st.Config.Thinking,
		Session:      s.session,
		Learned:      s.o.Learned,
		Snapshot:     snap,
		Key:          s.stretchKey,
		Stream:       s.o.Stream,
		Compose:      s.o.Compose,
		Compact:      s.compact,
		SteeringMode: agent.All,
		FollowUpMode: agent.All,
		BeforeToolCall: func(ctx context.Context, c agent.BeforeToolCallContext) (*agent.BeforeToolCallResult, error) {
			return s.running().beforeToolCall(ctx, c)
		},
		AfterToolCall: func(ctx context.Context, c agent.AfterToolCallContext) (*agent.AfterToolCallResult, error) {
			return s.running().afterToolCall(ctx, c)
		},
		FinishTurn: func(ctx context.Context, t agent.AgentTurnContext) *agent.AgentTurnDecision {
			return s.running().finishTurn(ctx, t)
		},
		PrepareNextTurn: func(ctx context.Context, t agent.AgentTurnContext) (*agent.AgentLoopTurnUpdate, error) {
			return s.running().prepareNextTurn(ctx, t)
		},
		TransformContext: func(ctx context.Context, m []ai.Message) []ai.Message {
			return s.running().transformContext(ctx, m)
		},
	}
	return agent.New(c)
}

// running is the runner of the stretch that runs, which the agent's hooks
// reach while it runs.
func (s *AgentSession[A]) running() *stretchHost[A] {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.host
}

// load makes the agent of a conversation read back from its file, as it
// goes on.
func (s *AgentSession[A]) load() error {
	s.mu.Lock()
	path, restored := s.path, s.restored
	s.mu.Unlock()
	if !restored {
		return nil
	}
	l, err := session.Load(path, s.o.Compose)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := l.Snapshot
	s.agent = s.newAgent(&snap)
	s.restored, s.fresh, s.loaded = false, true, snap.Messages
	if len(s.asked) > 0 {
		s.agent.CompactNext()
	}
	return nil
}
