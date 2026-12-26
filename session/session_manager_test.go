package session

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
)

func TestPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix permissions")
	}
	tr, dir := create(t, testHeader())
	appendAll(t, tr, msgs(user("m1", kindTask, "go", ai.ImageContent{Data: png, MimeType: "image/png"}))...)
	files := filepath.Join(filepath.Dir(tr.Path()), tr.Header().ID+".pictures")
	for path, want := range map[string]os.FileMode{
		dir: 0o700, filepath.Dir(tr.Path()): 0o700, tr.Path(): 0o600, files: 0o700, filepath.Join(files, "1.png"): 0o600,
	} {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Errorf("%s: %v, want %v", path, st.Mode().Perm(), want)
		}
	}
}

// Pictures the person shared are files next to the transcript, numbered on
// across an Open, and go with Remove.
func TestPicturesAndRemove(t *testing.T) {
	tr, dir := create(t, testHeader())
	jpg := ai.ImageContent{Data: []byte("jpeg bytes")}
	appendAll(t, tr, msgs(user("m1", kindTask, "go", ai.ImageContent{Data: png, MimeType: "image/png"}, jpg))...)
	tr.Close()
	tr, err := Open(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	appendAll(t, tr, msgs(user("m2", agent.KindSaid, "more", ai.ImageContent{Data: []byte("gif"), MimeType: "image/gif"}))...)
	files := filepath.Join(filepath.Dir(tr.Path()), tr.Header().ID+".pictures")
	entries, _ := os.ReadDir(files)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"1.png", "2.jpg", "3.gif"}) {
		t.Fatalf("files %v", names)
	}
	l, err := Load(tr.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Snapshot.Messages[0].Images(); !reflect.DeepEqual(got, []ai.ImageContent{{Data: png, MimeType: "image/png"}, {Data: jpg.Data}}) {
		t.Errorf("pictures %+v", got)
	}
	if got := l.Snapshot.Messages[1].Images(); !reflect.DeepEqual(got, []ai.ImageContent{{Data: []byte("gif"), MimeType: "image/gif"}}) {
		t.Errorf("pictures %+v", got)
	}

	// A picture that is gone is left out, not an error.
	os.Remove(filepath.Join(files, "2.jpg"))
	l, err = Load(tr.Path(), nil)
	if err != nil || len(l.Snapshot.Messages[0].Images()) != 1 {
		t.Errorf("a picture gone: %v", err)
	}

	tr.Close()
	if err := Remove(tr.Path()); err != nil {
		t.Fatal(err)
	}
	if err := Remove(tr.Path()); err != nil {
		t.Errorf("removing twice: %v", err)
	}
	if _, err := os.Stat(files); err == nil {
		t.Error("the pictures stay")
	}
	if infos, err := List(dir, time.Time{}); err != nil || len(infos) != 0 {
		t.Errorf("list %+v %v", infos, err)
	}
	if err := Remove(filepath.Join(dir, "x.txt")); err == nil {
		t.Error("removed what is not a transcript")
	}
}

func TestAppendErrors(t *testing.T) {
	tr, _ := create(t, testHeader())
	for _, e := range []Entry{{Type: "bogus"}, {Type: TypeMessage, ID: "m1", Kind: "Weird kind"}, {Type: TypeMessage, Kind: kindTask},
		{Type: TypeSend}, {Type: TypeClear}, {Type: TypeEnd}, {Type: TypeQueued}, {Type: TypeUnqueued}, {Type: "task"}} {
		if err := tr.Append(e); err == nil {
			t.Errorf("accepted %+v", e)
		}
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tr.Append(EndEntry("done", "", nil)); err != ErrClosed {
		t.Errorf("after Close: %v", err)
	}
	if err := tr.Sync(); err != ErrClosed {
		t.Errorf("sync after Close: %v", err)
	}
	if _, err := Create(t.TempDir(), Header{ID: "../x"}); err == nil {
		t.Error("an id with a slash")
	}
}

// Entries from several goroutines are whole lines.
func TestConcurrentAppend(t *testing.T) {
	tr, _ := create(t, testHeader())
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				if err := tr.Append(MessageEntry(user(fmt.Sprintf("m%d-%d", g, i), kindNote, strings.Repeat("<&>", 100)))); err != nil {
					t.Error(err)
				}
				if i%10 == 0 {
					tr.Sync()
				}
			}
		}()
	}
	wg.Wait()
	l, err := Load(tr.Path(), nil)
	if err != nil || len(l.Snapshot.Messages) != 400 {
		t.Fatalf("%d messages, %v", len(l.Snapshot.Messages), err)
	}
}

// Open then Append continues the same file and the same pictures counter.
func TestOpenContinues(t *testing.T) {
	tr, _ := create(t, testHeader())
	appendAll(t, tr, msgs(user("m1", kindTask, "go"))...)
	appendAll(t, tr, EndEntry("done", "ok", nil))
	tr.Close()
	tr, err := Open(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if tr.Header().Words != "open Clock" {
		t.Errorf("header %+v", tr.Header())
	}
	if !tr.Ended() {
		t.Error("an ended transcript opened as not ended")
	}
	appendAll(t, tr, msgs(user("m2", kindResume, "again"))...)
	if tr.Ended() {
		t.Error("still ended after a message")
	}
	appendAll(t, tr, EndEntry("done", "again", nil))
	if !tr.Ended() {
		t.Error("not ended after an end")
	}
	l, err := Load(tr.Path(), nil)
	if err != nil || !l.Ended || len(l.Snapshot.Messages) != 2 {
		t.Errorf("%+v %v", l, err)
	}
	if _, err := Open(filepath.Join(t.TempDir(), "none.jsonl")); err == nil {
		t.Error("opened what is not there")
	}
}
