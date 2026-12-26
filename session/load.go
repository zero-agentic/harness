package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
)

// Loaded is a transcript read back, with what agent.Config.Snapshot needs
// to go on from it.
type Loaded struct {
	Info
	// Snapshot is the conversation: the wire with its Cleared marks, the
	// id of each wire message, the log, the sends, the header's session,
	// and Seq.
	//
	// It holds no picture a tool returned (a transcript has none) and no
	// turn the crash cut in two: when the last turn of the model made calls
	// that were not all answered, the turn and everything after it is left
	// out, so that the conversation ends at a result or at the person's
	// message, and the next request is valid.
	Snapshot agent.Snapshot
	// Pending are the messages sent to the conversation that the model has
	// not read (TypeQueued), oldest first, for the harness to steer into the
	// next stretch.
	Pending []agent.Message
}

// logEntry is a message of the log with what Load needs to finish it.
type logEntry struct {
	msg      agent.Message
	pictures []Picture
	send     string // the wire id of the send that took it, if one did
}

// wireEntry is a message of the wire: one a message of the log made as it
// is (an assistant or tool message), a send, composed at the end, or a
// compaction, applied to the wire before it.
type wireEntry struct {
	id         string
	log        int   // the log index of the message, -1 for a send
	parts      []int // for a send, the log indexes of its parts
	compaction *agent.Compaction
}

// Load reads the transcript at path (the whole file, line by line) and
// rebuilds the conversation. compose makes the user message of a send from
// its parts, as agent.Config.Compose does; nil is its default (the parts'
// texts joined with a blank line, their pictures, Role ai.RoleUser). The
// pictures of the person's that are in the files come back with their bytes,
// except those of a message a clear took out of the conversation: those
// are as agent leaves them, the type without the bytes.
func Load(path string, compose func([]agent.Message) ai.UserMessage) (*Loaded, error) {
	if compose == nil {
		compose = composeDefault
	}
	l := &loader{files: picturesDir(path), compose: compose,
		byID: map[string]int{}, cleared: map[string]bool{}, queue: newQueue(), cut: newCutTurn()}
	info, err := readEntries(path, l.entry)
	if err != nil {
		return nil, err
	}
	snap, pending, err := l.conversation()
	if err != nil {
		return nil, inFile(path, err)
	}
	snap.Session, snap.Seq = info.Header.Session, info.Seq
	return &Loaded{Info: info, Snapshot: snap, Pending: pending}, nil
}

// loader gathers the entries of a transcript, then makes the conversation
// of them.
type loader struct {
	files   string
	compose func([]agent.Message) ai.UserMessage

	log     []logEntry
	byID    map[string]int // the log index of each message
	wire    []wireEntry
	cleared map[string]bool
	queue   *queue
	cut     *cutTurn
}

func (l *loader) entry(_ *Info, e Entry) error {
	switch e.Type {
	case TypeMessage:
		if err := l.add(e, logEntry{msg: messageOf(e), pictures: e.Images}); err != nil {
			return err
		}
		if e.Kind == agent.KindAssistant || e.Kind == agent.KindToolResult {
			l.wire = append(l.wire, wireEntry{id: e.ID, log: len(l.log) - 1})
		}
	case TypeSend:
		return l.send(e)
	case TypeCompaction:
		e.Kind = agent.KindSummary
		if err := l.add(e, logEntry{msg: agent.Message{ID: e.ID, Kind: e.Kind, At: e.At, Message: ai.UserText(e.Summary)}}); err != nil {
			return err
		}
		c := compactionOf(e)
		l.wire = append(l.wire, wireEntry{id: e.ID, log: len(l.log) - 1, compaction: &c})
	case TypeClear:
		for _, id := range e.IDs {
			l.cleared[id] = true
		}
	case TypeQueued:
		l.queue.queued(e)
	case TypeUnqueued:
		l.queue.unqueued(e)
	}
	return nil
}

// add adds the message of e to the log.
func (l *loader) add(e Entry, m logEntry) error {
	if _, dup := l.byID[e.ID]; dup {
		return fmt.Errorf("message id %s again", e.ID)
	}
	l.byID[e.ID] = len(l.log)
	l.log = append(l.log, m)
	l.cut.message(e)
	return nil
}

func (l *loader) send(e Entry) error {
	w := wireEntry{id: e.ID, log: -1}
	for _, id := range e.Parts {
		i, ok := l.byID[id]
		if !ok {
			return fmt.Errorf("send of the unknown message %s", id)
		}
		w.parts = append(w.parts, i)
		l.log[i].send = e.ID
	}
	l.wire = append(l.wire, w)
	return nil
}

// conversation is what the entries make: the snapshot, and the messages the
// model has not read.
func (l *loader) conversation() (agent.Snapshot, []agent.Message, error) {
	// A turn the crash cut in two goes, with what follows it.
	if k := l.cut.kept(); k < len(l.log) {
		l.wire = l.wire[:slices.IndexFunc(l.wire, func(w wireEntry) bool { return w.log == k })]
		l.log = l.log[:k]
	}
	snap := agent.Snapshot{Sends: map[string][]string{}}
	for i := range l.log {
		if err := l.finish(&l.log[i]); err != nil {
			return agent.Snapshot{}, nil, err
		}
		m := l.log[i].msg
		snap.Messages = append(snap.Messages, m)
		// A message the model read is no longer queued; one a cut turn took
		// with it is, again.
		l.queue.done(m.ID)
	}
	for _, w := range l.wire {
		if err := l.replay(&snap, w); err != nil {
			return agent.Snapshot{}, nil, err
		}
	}
	pending, err := l.queue.pending(l.files)
	return snap, pending, err
}

// finish gives a message of the log its pictures and its mark.
func (l *loader) finish(e *logEntry) error {
	var images []ai.ImageContent
	if e.send != "" && l.cleared[e.send] {
		for _, p := range e.pictures {
			images = append(images, ai.ImageContent{MimeType: p.MIME})
		}
	} else {
		var err error
		if images, err = readPictures(l.files, e.pictures); err != nil {
			return err
		}
	}
	if u, ok := e.msg.Message.(ai.UserMessage); ok && len(images) > 0 {
		e.msg.Message = ai.UserText(u.Text(), images...)
	}
	e.msg.Message = marked(e.msg.Message, l.cleared[e.msg.ID])
	return nil
}

// replay adds w to the wire, as the agent did.
func (l *loader) replay(snap *agent.Snapshot, w wireEntry) error {
	if c := w.compaction; c != nil {
		wire, ids, ok := agent.ApplyCompaction(snap.Wire, snap.IDs, w.id, *c)
		if !ok {
			return fmt.Errorf("compaction %s keeps the unknown message %s", w.id, c.FirstKept)
		}
		snap.Wire, snap.IDs, snap.Compaction = wire, ids, c
		return nil
	}
	var m ai.Message
	if w.log >= 0 {
		m = l.log[w.log].msg.Message
	} else {
		ids := make([]string, len(w.parts))
		var parts []agent.Message
		for i, p := range w.parts {
			ids[i] = l.log[p].msg.ID
			parts = append(parts, l.log[p].msg)
		}
		snap.Sends[w.id] = ids
		m = l.compose(parts)
	}
	was := agent.Message{Message: m}
	snap.Wire = append(snap.Wire, marked(m, was.Cleared() || l.cleared[w.id]))
	snap.IDs = append(snap.IDs, w.id)
	return nil
}

// messageOf is the message of a message entry, without its pictures.
func messageOf(e Entry) agent.Message {
	m := agent.Message{ID: e.ID, Kind: e.Kind, From: e.From, At: e.At, Quotes: e.Quotes}
	switch e.Kind {
	case agent.KindAssistant:
		am := ai.AssistantMessage{Content: e.Content, API: e.API, ResponseModel: e.ResponseModel, StopReason: e.Stop, Effort: e.Effort}
		if e.Model != nil {
			am.Provider, am.Model = e.Model.Provider, e.Model.ID
		}
		if e.Usage != nil {
			am.Usage = e.Usage.LLM()
		}
		m.Message = am
	case agent.KindToolResult:
		m.Message, m.Details = ai.ToolResult(e.CallID, e.Tool, e.Text, e.Error), e.Details
	default:
		m.Message, m.Details = ai.UserText(e.Text), e.Details
	}
	return m
}

// readPictures reads the pictures of a message from the folder dir, but for
// those that are gone.
func readPictures(dir string, pictures []Picture) ([]ai.ImageContent, error) {
	var out []ai.ImageContent
	for _, p := range pictures {
		data, err := readPicture(dir, p.File)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, ai.ImageContent{Data: data, MimeType: p.MIME})
	}
	return out, nil
}

func readPicture(dir, name string) ([]byte, error) {
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || name == ".." {
		return nil, fmt.Errorf("bad picture name %q", name)
	}
	return os.ReadFile(filepath.Join(dir, name))
}

// marked is m with the mark Cleared.
func marked(m ai.Message, cleared bool) ai.Message {
	switch m := m.(type) {
	case ai.UserMessage:
		m.Cleared = cleared
		return m
	case ai.ToolResultMessage:
		m.Cleared = cleared
		return m
	}
	return m
}

// composeDefault is agent.Config.Compose's default.
func composeDefault(parts []agent.Message) ai.UserMessage {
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
