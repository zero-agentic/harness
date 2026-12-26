package session

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
)

// Outline is a conversation as the person follows it: its stretches, the
// messages sent to it that the model read, and those that wait. It is read
// without rebuilding what the model read (Load).
type Outline struct {
	Info
	Stretches []Stretch
	// Said are the messages of the person and of agents (KindSaid) the model
	// read, in order, with their pictures' types but not their bytes.
	Said []agent.Message
	// Pending are the messages the model has not read, oldest first, with
	// their pictures. Returned are those a stop gave back to the person,
	// not yet taken.
	Pending  []agent.Message
	Returned []agent.Message
	// Switches are the changes of the model (TypeModel), in order.
	Switches []Switch
	// Context is the context of the last answer's request, as its usage
	// tells it; 0 when no answer told it since the latest compaction.
	Context int64
	// Compactions are the summaries of the conversation, in order.
	Compactions []Compaction
	// Calls are the model's tool calls that have a result, in the order of
	// their results.
	Calls []Call
	// App are the changes of the app's own state (TypeApp), in order.
	App []json.RawMessage `json:",omitempty"`
}

// Call is a tool call of the model's and its result.
type Call struct {
	// At is when the result came, Head its first line, and Error whether
	// the call failed.
	At    time.Time
	Call  ai.ToolCall
	Head  string
	Error bool
	// First is the first call of its answer, and Answer the rest of that
	// answer, its words and thinking, on the first call only. Asked is
	// when the answer came.
	First  bool
	Answer []ai.Content
	Asked  time.Time
}

// Compaction is a summary of the start of a conversation, as the outline
// tells it.
type Compaction struct {
	At           time.Time
	Reason       string
	TokensBefore int64
	// Tokens is what the summary's requests used, and Cost that usage in
	// US dollars when the model's prices are known.
	Tokens ai.Usage
	Cost   float64
}

// Switch is a change of the conversation's model.
type Switch struct {
	At    time.Time
	Model Model
}

// Stretch is one run of the model in a conversation: the start, or a
// continue.
type Stretch struct {
	Started time.Time
	// By is the agent that started or continued it, empty for the person.
	By string
	// Opening is what it began with: the task's words for the first, the
	// words of the messages that continued it for the others.
	Opening string
	// Ended is zero for a stretch with no end (running, or cut off).
	Ended   time.Time
	End     string
	Summary string
	Met     *bool
	// Results counts the tool results, and Tokens sums the model's usage.
	// Cost is that usage in US dollars, each turn priced with the model that
	// wrote it at its time; a model without prices adds nothing.
	Results int
	Tokens  ai.Usage
	Cost    float64
}

// ReadOutline reads the transcript at path, the whole file line by line.
// resolve gives a model of the transcript what is known of it, its cost
// among it.
func ReadOutline(path string, resolve func(ai.Model) ai.Model) (Outline, error) {
	o := &outliner{resolve: resolve, out: Outline{Stretches: []Stretch{{}}}, opened: true, queue: newQueue(), cut: newCutTurn(),
		said: map[string]string{}, models: map[[2]string]Model{}, asked: map[string]askedCall{}}
	info, err := readEntries(path, o.entry)
	if err != nil {
		return Outline{}, err
	}
	out, err := o.outline(picturesDir(path))
	if err != nil {
		return Outline{}, inFile(path, err)
	}
	h, first := info.Header, &out.Stretches[0]
	first.Started, first.By, first.Opening = h.Created, h.By, h.Words
	out.Info = info
	return out, nil
}

// outliner gathers what an outline tells from the entries of a transcript.
type outliner struct {
	resolve func(ai.Model) ai.Model
	out     Outline
	queue   *queue
	cut     *cutTurn
	// ids are the messages', in order, and said the words of those of the
	// person and of agents.
	ids  []string
	said map[string]string
	// opened says the current stretch's first send was seen.
	opened bool
	// models are those the conversation switched to, by provider and id, for
	// the price of each turn.
	models map[[2]string]Model
	// asked are the calls that wait for their result, by id; calls those
	// that have it.
	asked map[string]askedCall
	calls []askedCall
}

// askedCall is a call of the outline and the index of its answer among the
// messages.
type askedCall struct {
	Call
	msg int
}

func (o *outliner) entry(so *Info, e Entry) error {
	cur := &o.out.Stretches[len(o.out.Stretches)-1]
	switch e.Type {
	case TypeStretch:
		o.out.Stretches = append(o.out.Stretches, Stretch{Started: e.At, By: e.By})
		o.opened = false
	case TypeModel:
		o.models[[2]string{e.Model.Provider, e.Model.ID}] = *e.Model
		o.out.Switches = append(o.out.Switches, Switch{At: e.At, Model: *e.Model})
	case TypeMessage:
		o.message(e)
		switch e.Kind {
		case agent.KindToolResult:
			cur.Results++
		case agent.KindAssistant:
			o.spend(cur, so, e)
		}
	case TypeCompaction:
		o.message(Entry{ID: e.ID, Kind: agent.KindSummary})
		o.out.Context = 0
		tokens, cost := o.spend(cur, so, e)
		o.out.Compactions = append(o.out.Compactions, Compaction{At: e.At, Reason: e.Reason, TokensBefore: e.TokensBefore, Tokens: tokens, Cost: cost})
	case TypeUsage:
		o.spend(cur, so, e)
	case TypeSend:
		if !o.opened {
			o.opened = true
			cur.Opening = o.words(e.Parts)
		}
	case TypeQueued:
		o.queue.queued(e)
	case TypeUnqueued:
		o.queue.unqueued(e)
	case TypeApp:
		o.out.App = append(o.out.App, e.Details)
	case TypeEnd:
		cur.Ended, cur.End, cur.Summary, cur.Met = e.At, e.End, e.Summary, e.Met
	}
	return nil
}

func (o *outliner) message(e Entry) {
	o.cut.message(e)
	o.ids = append(o.ids, e.ID)
	switch e.Kind {
	case agent.KindSaid:
		m := messageOf(e)
		var images []ai.ImageContent
		for _, p := range e.Images {
			images = append(images, ai.ImageContent{MimeType: p.MIME})
		}
		if len(images) > 0 {
			m.Message = ai.UserText(e.Text, images...)
		}
		o.out.Said = append(o.out.Said, m)
		o.said[e.ID] = e.Text
	case agent.KindAssistant:
		o.answer(e)
	case agent.KindToolResult:
		if c, ok := o.asked[e.CallID]; ok {
			delete(o.asked, e.CallID)
			c.At, c.Error = e.At, e.Error
			c.Head, _, _ = strings.Cut(e.Text, "\n")
			o.calls = append(o.calls, c)
		}
	}
}

// answer notes the calls of the model's answer e, the first with the rest
// of the answer, and the context it tells.
func (o *outliner) answer(e Entry) {
	var rest []ai.Content
	for _, b := range e.Content {
		switch b.(type) {
		case ai.TextContent, ai.ThinkingContent:
			rest = append(rest, b)
		}
	}
	first := true
	for _, b := range e.Content {
		if c, ok := b.(ai.ToolCall); ok {
			o.asked[c.ID] = askedCall{Call: Call{Call: c, First: first, Answer: rest, Asked: e.At}, msg: len(o.ids) - 1}
			first, rest = false, nil
		}
	}
	if e.Usage != nil && e.Stop != ai.StopReasonError && e.Stop != ai.StopReasonAborted {
		o.out.Context = e.Usage.Input + e.Usage.Output + e.Usage.CacheRead + e.Usage.CacheWrite
	}
}

// spend adds the usage of e to the stretch cur, priced with its model.
func (o *outliner) spend(cur *Stretch, so *Info, e Entry) (tokens ai.Usage, cost float64) {
	if e.Usage == nil {
		return ai.Usage{}, 0
	}
	tokens = e.Usage.LLM()
	cost, _ = ai.CalculateCost(o.resolve(o.modelOf(so, e).LLM()), e.At, tokens)
	cur.Tokens = addTokens(cur.Tokens, tokens)
	cur.Cost += cost
	return tokens, cost
}

// modelOf is the model e names, as the conversation knows it; the one it
// goes on with when e names none.
func (o *outliner) modelOf(so *Info, e Entry) Model {
	if e.Model == nil {
		return so.Model
	}
	if m, ok := o.models[[2]string{e.Model.Provider, e.Model.ID}]; ok {
		return m
	}
	if h := so.Header.Model; h.Provider == e.Model.Provider && h.ID == e.Model.ID {
		return h
	}
	return *e.Model
}

// words are the words of the messages ids.
func (o *outliner) words(ids []string) string {
	var out []string
	for _, id := range ids {
		if t := o.said[id]; t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n\n")
}

// outline is what the entries tell. As for Load, the model read the
// messages the conversation keeps.
func (o *outliner) outline(files string) (Outline, error) {
	k := o.cut.kept()
	o.queue.done(o.ids[:k]...)
	o.out.Said = slices.DeleteFunc(o.out.Said, func(m agent.Message) bool { return slices.Contains(o.ids[k:], m.ID) })
	for _, c := range o.calls {
		if c.msg < k {
			o.out.Calls = append(o.out.Calls, c.Call)
		}
	}
	var err error
	if o.out.Pending, err = o.queue.pending(files); err != nil {
		return Outline{}, err
	}
	o.out.Returned, err = o.queue.returnedList(files)
	return o.out, err
}

func addTokens(a, b ai.Usage) ai.Usage {
	return ai.Usage{Input: a.Input + b.Input, Output: a.Output + b.Output,
		CacheRead: a.CacheRead + b.CacheRead, CacheWrite: a.CacheWrite + b.CacheWrite,
		TotalTokens: a.TotalTokens + b.TotalTokens}
}
