package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/providers"
)

// The messages that wait are those queued, less those read and those that
// left their queue, whatever the order of the lines; a message keeps the id
// it was queued with, and one returned is listed until it is taken.
func TestQueuedMessages(t *testing.T) {
	tr, _ := create(t, testHeader())
	q := func(id, text, queue string) Entry {
		return QueuedEntry(agent.Message{ID: id, From: "", Quotes: []string{"q"}, Message: ai.UserText(text)}, queue)
	}
	appendAll(t, tr, msgs(user("m1", kindTask, "go"))...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}))
	// m3 is read before its queued line is written.
	appendAll(t, tr, msgs(assistant("m2", "ok"), user("m3", agent.KindSaid, "read first"))...)
	appendAll(t, tr, SendEntry("m3", []string{"m3"}), q("m3", "read first", QueueSteer), q("m4", "steered", QueueSteer),
		q("m5", "taken back", QueueSteer), q("m6", "later", QueueFollowUp), q("m8", "returned", QueueSteer), UnqueuedEntry(ReasonTaken, "m5"),
		UnqueuedEntry(ReasonReturned, "m8"))
	l, err := Load(tr.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := idsOf(l.Pending); !slices.Equal(got, []string{"m4", "m6"}) {
		t.Fatalf("pending %v", got)
	}
	if p := l.Pending[0]; p.Text() != "steered" || p.Kind != agent.KindSaid || !slices.Equal(p.Quotes, []string{"q"}) {
		t.Errorf("pending %+v", p)
	}
	if l.Snapshot.Seq != 8 {
		t.Errorf("seq %d, with the messages that left", l.Snapshot.Seq)
	}
	o, err := ReadOutline(tr.Path(), providers.Normalize)
	if err != nil || !slices.Equal(idsOf(o.Pending), []string{"m4", "m6"}) || !slices.Equal(idsOf(o.Returned), []string{"m8"}) || o.Seq != 8 {
		t.Errorf("outline pending %v returned %v seq %d %v", idsOf(o.Pending), idsOf(o.Returned), o.Seq, err)
	}
	// Read later, as the id it was queued with; the returned one taken.
	appendAll(t, tr, msgs(assistant("m7", "more"), user("m4", agent.KindSaid, "steered"))...)
	appendAll(t, tr, UnqueuedEntry(ReasonTaken, "m8"))
	if l, err := Load(tr.Path(), nil); err != nil || !slices.Equal(idsOf(l.Pending), []string{"m6"}) {
		t.Errorf("after reading: %v %v", idsOf(l.Pending), err)
	}
	if o, err := ReadOutline(tr.Path(), providers.Normalize); err != nil || len(o.Returned) != 0 {
		t.Errorf("returned after taking: %v %v", idsOf(o.Returned), err)
	}
	if err := tr.Append(UnqueuedEntry("withdrawn", "m6")); err == nil {
		t.Error("an unknown reason was written")
	}
}

func TestQueuedPictures(t *testing.T) {
	tr, _ := create(t, testHeader())
	files := filepath.Join(filepath.Dir(tr.Path()), tr.Header().ID+".pictures")
	gif := ai.ImageContent{Data: []byte("gif"), MimeType: "image/gif"}
	webp := ai.ImageContent{Data: []byte("webp"), MimeType: "image/webp"}
	details := json.RawMessage(`{"screen":true}`)
	appendAll(t, tr, msgs(user("m1", kindTask, "go"))...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}),
		QueuedEntry(agent.Message{ID: "m2", Details: details, Message: ai.UserText("look again", png0(), gif)}, QueueSteer),
		QueuedEntry(agent.Message{ID: "m3", Message: ai.UserText("this", webp)}, QueueSteer))
	names := func() []string {
		var out []string
		entries, _ := os.ReadDir(files)
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	if got := names(); !slices.Equal(got, []string{"1.png", "2.gif", "3.webp"}) {
		t.Fatalf("files %v", got)
	}
	tr.Close()
	tr, err := Open(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	for _, read := range []func(string) ([]agent.Message, error){
		func(path string) ([]agent.Message, error) { l, err := Load(path, nil); return l.Pending, err },
		func(path string) ([]agent.Message, error) {
			o, err := ReadOutline(path, providers.Normalize)
			return o.Pending, err
		},
	} {
		p, err := read(tr.Path())
		if err != nil || len(p) != 2 {
			t.Fatalf("pending %v %v", p, err)
		}
		if p[0].Text() != "look again" || string(p[0].Details) != string(details) ||
			!reflect.DeepEqual(p[0].Images(), []ai.ImageContent{png0(), gif}) {
			t.Errorf("queued %+v", p[0])
		}
	}

	// Read after the restart, it names the queued files; returned, its
	// files stay until it is taken.
	appendAll(t, tr, msgs(assistant("m4", "ok"), user("m2", agent.KindSaid, "look again", png0(), gif))...)
	appendAll(t, tr, UnqueuedEntry(ReasonReturned, "m3"))
	if got := names(); !slices.Equal(got, []string{"1.png", "2.gif", "3.webp"}) {
		t.Errorf("files %v", got)
	}
	if o, err := ReadOutline(tr.Path(), providers.Normalize); err != nil || len(o.Returned) != 1 || !reflect.DeepEqual(o.Returned[0].Images(), []ai.ImageContent{webp}) {
		t.Errorf("returned %+v %v", o.Returned, err)
	}
	appendAll(t, tr, UnqueuedEntry(ReasonTaken, "m3"))
	if got := names(); !slices.Equal(got, []string{"1.png", "2.gif"}) {
		t.Errorf("files %v", got)
	}
	l, err := Load(tr.Path(), nil)
	if err != nil || len(l.Pending) != 0 {
		t.Fatalf("pending %v %v", l.Pending, err)
	}
	if got := l.Snapshot.Messages[2].Images(); !reflect.DeepEqual(got, []ai.ImageContent{png0(), gif}) {
		t.Errorf("read %+v", got)
	}
	o, err := ReadOutline(tr.Path(), providers.Normalize)
	if err != nil || len(o.Said) != 1 || len(o.Said[0].Images()) != 2 || o.Said[0].Images()[0].Data != nil {
		t.Errorf("said %+v %v", o.Said, err)
	}
}

func png0() ai.ImageContent { return ai.ImageContent{Data: png, MimeType: "image/png"} }
