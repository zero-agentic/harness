// Package agent is the loop of an agent: the model's turns, the calls to its
// tools, the person's messages that arrive while it works, and the order in
// which these reach the model. What an agent is for is the caller's, and so
// is what is kept of a conversation (Subscribe).
//
// An Agent keeps two views of one conversation. The log (Messages) is what
// happened: every message has an id, a kind and a sender. The wire is what
// the model is given (ai.Message), in the order the APIs need: the results of
// the model's calls, then one user message that Config.Compose makes of
// everything sent with them.
package agent

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/zero-agentic/harness/ai"
)

// ErrRunning: Run was called while another Run of the agent is going.
var ErrRunning = errors.New("agent: already running")

// Agent runs one conversation with one model. Its methods may be called
// from any goroutine, except that two Runs must not overlap. Subscribers
// and the hooks of Config run on the goroutine of Run, one at a time.
type Agent struct {
	cfg Config

	// mu guards the fields below. It is never held while a hook, a
	// subscriber, a tool or Send runs.
	mu      sync.Mutex
	running bool
	seq     int
	// wire, ids: the conversation as the model is given it, and the id of
	// each message (Snapshot). Tool results join the wire when their call is
	// answered, so that it ends at the last answer or at the last send.
	wire []ai.Message
	ids  []string
	// log is the conversation as the person reads it; byID finds a message
	// of it.
	log  []Message
	byID map[string]int
	// sends maps the id of a user message of the wire to the ids of the log
	// messages that Compose made it of, so that what clearing frees is freed
	// in the log as well.
	sends   map[string][]string
	session string
	// model and key are what the requests go to (Config.Model, the key
	// of Config.Key), until SetModel changes them; keyed says SetModel
	// gave the key.
	model ai.Model
	key   string
	keyed bool
	// thinking is the level of the requests (Config.Thinking), until
	// SetThinking changes it.
	thinking ai.ThinkingLevel
	// system and tools are what the requests carry (Config.System and
	// Tools), until a context update changes them.
	system string
	tools  []AgentTool
	// steering and followUp are the queues; tail holds the parts that wait
	// for the next send: guides, notes and follow-ups that no send has
	// carried yet.
	steering PendingMessageQueue
	followUp PendingMessageQueue
	tail     []Message
	subs     []*subscription
	// compaction is the latest compaction, whose summary is wire[0];
	// compactNext says the next request compacts first (CompactNext).
	compaction  *Compaction
	compactNext bool
}

type subscription struct {
	f   func(Event)
	off atomic.Bool
}

// New returns an agent that starts with c.Snapshot, or an empty
// conversation. It panics when c.Stream is nil.
func New(c Config) *Agent {
	if c.Stream == nil {
		panic("agent: Config.Stream is nil")
	}
	a := &Agent{cfg: c, byID: map[string]int{}, sends: map[string][]string{}, session: c.Session, model: c.Model, thinking: c.Thinking,
		system: c.System, tools: slices.Clone(c.Tools), steering: PendingMessageQueue{Mode: c.SteeringMode},
		followUp: PendingMessageQueue{Mode: c.FollowUpMode}}
	if s := c.Snapshot; s != nil {
		a.wire = slices.Clone(s.Wire)
		a.ids = slices.Clone(s.IDs)
		for len(a.ids) < len(a.wire) {
			a.ids = append(a.ids, "")
		}
		a.ids = a.ids[:len(a.wire)]
		a.log = slices.Clone(s.Messages)
		for i, m := range a.log {
			a.byID[m.ID] = i
			a.seen(m.ID)
		}
		for _, id := range a.ids {
			a.seen(id)
		}
		a.seq = max(a.seq, s.Seq)
		a.compaction = s.Compaction
		maps.Copy(a.sends, s.Sends)
		if s.Session != "" {
			a.session = s.Session
		}
		a.tail = a.unsent()
	}
	return a
}

// Run sends first, and whatever else waits to be sent, to the model and goes
// on until the run ends. It blocks, reports the end through RunEnd too, and
// returns End{Failed, ErrRunning} at once while another Run is going.
//
// A turn: Config.PrepareNextTurn (after the first), Config.Compact, the send
// composed (first, then the messages that wait, then the steering messages),
// Config.PrepareRequest, ai.ClearOld, Config.TransformContext, the request,
// the calls of its answer, Config.FinishTurn. The Run goes on for calls that
// did not all say Terminate, for steering messages, for follow-ups, and for
// ActionContinue, in this order. Every call gets a result, also when the
// context is done, so that the conversation stays valid; what was not sent
// goes with the next Run.
func (a *Agent) Run(ctx context.Context, first ...Message) End {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return End{Reason: Failed, Err: ErrRunning}
	}
	a.running = true
	r := &run{a: a, ctx: ctx, from: len(a.log)}
	a.mu.Unlock()
	end := r.loop(first)
	a.emit(RunEnd{End: end})
	a.mu.Lock()
	a.running = false
	a.mu.Unlock()
	return end
}

// Steer queues m for the model's next request, after the calls of the
// turn in flight, and returns it with its id ("m<n>", from the agent's own
// counter), Kind KindSaid when it had none, and At now when it was zero.
// m.Text is what the person wrote; Config.Compose makes the model's text of
// it. It may be called while no Run is going: the next Run polls it at its
// start. Taking it fires MessageAdded.
func (a *Agent) Steer(m Message) Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	m = a.queued(m)
	a.steering.Enqueue(m)
	return m
}

// FollowUp queues m (given an id as Steer does) for when the agent would
// stop: no calls left and nothing steered. Taking it fires MessageAdded.
func (a *Agent) FollowUp(m Message) Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	m = a.queued(m)
	a.followUp.Enqueue(m)
	return m
}

// queued is m as a queue keeps it. The caller holds a.mu.
func (a *Agent) queued(m Message) Message {
	m = a.given(m)
	if m.Kind == "" {
		m.Kind = KindSaid
	}
	return m
}

// SetSteeringMode sets how the queue of Steer gives its messages, from the
// next poll on.
func (a *Agent) SetSteeringMode(mode QueueMode) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.steering.Mode = mode
}

// SetFollowUpMode sets how the queue of FollowUp gives its messages, from the
// next poll on.
func (a *Agent) SetFollowUpMode(mode QueueMode) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.followUp.Mode = mode
}

// ClearSteeringQueue removes the queued steering messages and returns
// them.
func (a *Agent) ClearSteeringQueue() []Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.steering.messages
	a.steering.Clear()
	return out
}

// ClearFollowUpQueue removes the queued follow-ups and returns them.
func (a *Agent) ClearFollowUpQueue() []Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.followUp.messages
	a.followUp.Clear()
	return out
}

// ClearAllQueues removes the messages of both queues and returns them.
func (a *Agent) ClearAllQueues() (steering, followUp []Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	steering, followUp = a.steering.messages, a.followUp.messages
	a.steering.Clear()
	a.followUp.Clear()
	return steering, followUp
}

// HasQueuedMessages reports whether either queue holds a message.
func (a *Agent) HasQueuedMessages() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.steering.HasItems() || a.followUp.HasItems()
}

// PeekQueuedMessages returns what the next poll would take, without taking
// it: steering first, else the follow-ups.
func (a *Agent) PeekQueuedMessages() []Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p := a.steering.Peek(); len(p) > 0 {
		return p
	}
	return a.followUp.Peek()
}

// CanContinue reports whether a Run with no first messages has something
// to send: the wire does not end at an answer of the model, or messages
// wait to be sent or in a queue.
func (a *Agent) CanContinue() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.tail) > 0 || a.steering.HasItems() || a.followUp.HasItems() {
		return true
	}
	if n := len(a.wire); n > 0 {
		_, answer := a.wire[n-1].(ai.AssistantMessage)
		return !answer
	}
	return false
}

// Append adds messages to the log, each with a MessageAdded, to be sent
// with the next request after those that wait already. Messages that name no
// kind are KindCustom. It returns them with their ids.
func (a *Agent) Append(ms ...Message) []Message { return a.appendTail(ms, KindCustom) }

// SetSystemPrompt makes s the system prompt from the next request on.
func (a *Agent) SetSystemPrompt(s string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.system = s
}

// SetTools makes t the tools from the next turn on.
func (a *Agent) SetTools(t []AgentTool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tools = slices.Clone(t)
}

// SetModel makes m, with its API key, the model of the requests from the
// next one on: a request in flight goes on with the model it went to. The
// key stays for the agent's later Runs, which ask Config.Key no more. It
// may be called from any goroutine, while a Run goes or not.
func (a *Agent) SetModel(m ai.Model, key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.model, a.key, a.keyed = m, key, true
}

// DropKey forgets the API key; a later Run asks Config.Key again.
func (a *Agent) DropKey() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.key, a.keyed = "", false
}

// SetThinking makes l the thinking level of the requests from the next
// one on. It may be called from any goroutine, while a Run goes or not.
func (a *Agent) SetThinking(l ai.ThinkingLevel) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.thinking = l
}

// thinkingLevel returns the thinking level of the next request.
func (a *Agent) thinkingLevel() ai.ThinkingLevel {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.thinking
}

// Model returns the model of the next request.
func (a *Agent) Model() ai.Model {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.model
}

// Messages returns a copy of the log: every message that joined the
// conversation (those of a Snapshot's Messages first), in the order of
// their MessageAdded.
func (a *Agent) Messages() []Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.log)
}

// Snapshot returns a copy of the agent's state as Config.Snapshot takes
// it: the wire with its Cleared marks, the id of each wire message, the
// log, the sends and the session. A New agent given this
// Snapshot builds the same next request as this one.
func (a *Agent) Snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Snapshot{Wire: slices.Clone(a.wire), IDs: slices.Clone(a.ids), Messages: slices.Clone(a.log),
		Session: a.session, Seq: a.seq, Compaction: a.compaction, Sends: maps.Clone(a.sends)}
}

// Subscribe calls f with every Event, in order, on the goroutine of Run,
// until the returned cancel is called (it may be called more than once).
// A subscriber must not block, and must not call Run. Subscribers are
// called in the order they subscribed. Events of a Run that began before
// Subscribe are not replayed.
func (a *Agent) Subscribe(f func(Event)) (cancel func()) {
	s := &subscription{f: f}
	a.mu.Lock()
	a.subs = append(a.subs, s)
	a.mu.Unlock()
	return func() {
		s.off.Store(true)
		a.mu.Lock()
		a.subs = slices.DeleteFunc(a.subs, func(o *subscription) bool { return o == s })
		a.mu.Unlock()
	}
}
