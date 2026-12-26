package session

import (
	"os"
	"strings"
	"testing"
)

// Peek reads the last whole line, however long, and passes over a line a
// crash cut.
func TestPeek(t *testing.T) {
	tr, _ := create(t, testHeader())
	if b, err := Peek(tr.Path()); err != nil || b.Ended || !b.Last.Equal(testHeader().Created) || b.Ref != "t_1" || b.Words != "open Clock" {
		t.Fatalf("header only: %+v %v", b, err)
	}
	long := strings.Repeat("a long summary ", 3*peekChunk/15)
	met := true
	appendAll(t, tr, msgs(user("m1", kindTask, strings.Repeat("x", 2*peekChunk)))...)
	appendAll(t, tr, EndEntry("done", long, &met))
	b, err := Peek(tr.Path())
	if err != nil || !b.Ended || b.End != "done" || b.Summary != long || b.Met == nil || !*b.Met || b.Path != tr.Path() {
		t.Fatalf("long: ended %v %q met %v %v", b.Ended, b.End, b.Met, err)
	}
	tr.Close()
	for name, stub := range map[string]string{
		"a part of a line":       `{"type":"message","kind":"said","id":"m40","at":"2026`,
		"a whole line, not JSON": "{\"type\":\"message\",\"kind\n",
	} {
		f, err := os.OpenFile(tr.Path(), os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(stub)
		f.Close()
		if b, err := Peek(tr.Path()); err != nil || !b.Ended || b.Summary != long {
			t.Errorf("%s: %+v %v", name, b.Ended, err)
		}
		tr2, err := Open(tr.Path())
		if err != nil {
			t.Fatal(err)
		}
		tr2.Close()
	}
}

func TestEndDetection(t *testing.T) {
	tr, _ := create(t, testHeader())
	check := func(name string, ended bool, end string) {
		t.Helper()
		info, err := Stat(tr.Path())
		if err != nil {
			t.Fatal(err)
		}
		if info.Ended != ended || info.End != end {
			t.Errorf("%s: ended %v %q", name, info.Ended, info.End)
		}
		l, err := Load(tr.Path(), nil)
		if err != nil || l.Ended != ended {
			t.Errorf("%s: load ended %v %v", name, l.Ended, err)
		}
	}
	check("header only", false, "")
	appendAll(t, tr, msgs(user("m1", kindTask, "go"))...)
	check("running", false, "")
	appendAll(t, tr, EndEntry("done", "all <done>", nil))
	check("done", true, "done")
	info, _ := Stat(tr.Path())
	if info.Summary != "all <done>" || info.Last.IsZero() {
		t.Errorf("info %+v", info)
	}
	appendAll(t, tr, msgs(user("m2", kindResume, "again"))...)
	check("continued", false, "")
	appendAll(t, tr, EndEntry("interrupted", "", nil))
	check("dismissed", true, "interrupted")
}
