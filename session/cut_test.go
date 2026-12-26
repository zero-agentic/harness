package session

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zero-agentic/harness/agent"
)

// A last line cut anywhere is dropped, by Load and by the next Open.
func TestCutLastLine(t *testing.T) {
	tr, _ := create(t, testHeader())
	appendAll(t, tr, msgs(user("m1", kindTask, "go"))...)
	appendAll(t, tr, SendEntry("m1", []string{"m1"}))
	appendAll(t, tr, msgs(assistant("m2", "I will <tap> & go"))...)
	good, _ := os.ReadFile(tr.Path())
	appendAll(t, tr, msgs(user("m3", agent.KindSaid, "and then? <this> is the line that is cut"))...)
	tr.Close()
	full, _ := os.ReadFile(tr.Path())
	if !bytes.HasPrefix(full, good) {
		t.Fatal("the file is not append only")
	}

	for cut := len(good); cut <= len(full); cut++ {
		path := filepath.Join(t.TempDir(), "x.jsonl")
		if err := os.WriteFile(path, full[:cut], 0o600); err != nil {
			t.Fatal(err)
		}
		wantLast := "m2"
		if cut == len(full) {
			wantLast = "m3"
		}
		l, err := Load(path, nil)
		if err != nil {
			t.Fatalf("cut at %d: %v", cut, err)
		}
		if got := idsOf(l.Snapshot.Messages); got[len(got)-1] != wantLast {
			t.Fatalf("cut at %d: log %v", cut, got)
		}
		info, err := Stat(path)
		if err != nil || info.Turns != 1 {
			t.Fatalf("cut at %d: stat %+v %v", cut, info, err)
		}

		// Open cuts the stub off, and what is appended next is a line.
		tr2, err := Open(path)
		if err != nil {
			t.Fatalf("cut at %d: open: %v", cut, err)
		}
		appendAll(t, tr2, msgs(user("m9", kindNote, "after"))...)
		tr2.Close()
		l, err = Load(path, nil)
		if err != nil {
			t.Fatalf("cut at %d: after open: %v", cut, err)
		}
		if got := idsOf(l.Snapshot.Messages); got[len(got)-1] != "m9" || len(got) != map[string]int{"m2": 3, "m3": 4}[wantLast] {
			t.Fatalf("cut at %d: log %v", cut, got)
		}
		for _, line := range readLines(t, path) {
			if !json.Valid(line) {
				t.Fatalf("cut at %d: not a line: %q", cut, line)
			}
		}
	}

	// A last line with its newline that is not JSON is dropped too; one in
	// the middle is an error.
	path := filepath.Join(t.TempDir(), "x.jsonl")
	os.WriteFile(path, append(slices.Clone(good), "{garbage}\n"...), 0o600)
	if l, err := Load(path, nil); err != nil || len(l.Snapshot.Messages) != 2 {
		t.Errorf("garbage last line: %v", err)
	}
	os.WriteFile(path, append(append(slices.Clone(good), "{garbage}\n"...), full[len(good):]...), 0o600)
	if _, err := Load(path, nil); err == nil {
		t.Error("a bad line in the middle was accepted")
	}
	// No header.
	os.WriteFile(path, []byte(`{"type":"end","end":"done"}`+"\n"), 0o600)
	if _, err := Stat(path); err == nil {
		t.Error("a file without a header was accepted")
	}
}

// Open cuts a stub a crash left, through a handle that may append only
// (which on Windows may not set the end of the file), and Stat tells the
// highest message number for the next id.
func TestOpenCutsTheStub(t *testing.T) {
	tr, _ := create(t, testHeader())
	appendAll(t, tr, msgs(user("m1", kindTask, "go"), assistant("m7", "ok"))...)
	appendAll(t, tr, SendEntry("m9", []string{"m1"}))
	appendAll(t, tr, msgs(user("e12", agent.KindSaid, "words"))...)
	tr.Close()
	good, err := os.ReadFile(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(tr.Path(), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"type":"message","kind":"said","id":"m40","at":"2026`)
	f.Close()

	if info, err := Stat(tr.Path()); err != nil || info.Seq != 9 {
		t.Fatalf("stat: %+v, %v", info, err)
	}
	tr2, err := Open(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Close()
	if cut, _ := os.ReadFile(tr.Path()); !bytes.Equal(cut, good) {
		t.Fatalf("the stub stays: %q", cut[len(good):])
	}
	appendAll(t, tr2, msgs(user("m10", kindNote, "after"))...)
	if info, err := Stat(tr.Path()); err != nil || info.Seq != 10 {
		t.Fatalf("stat after: %+v, %v", info, err)
	}
}
