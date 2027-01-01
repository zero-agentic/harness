package tools

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

// TestBeforeWrite: write and edit tell what they change before they change
// it, and its error keeps the file.
func TestBeforeWrite(t *testing.T) {
	dir := tempDir(t)
	path := filepath.Join(dir, "a.txt")
	var heard []FileChange
	var refuse error
	before := func(c FileChange) error { heard = append(heard, c); return refuse }
	write := NewWriteToolDefinition(dir, WriteToolOptions{BeforeWrite: before})
	edit := NewEditToolDefinition(dir, EditToolOptions{BeforeWrite: before})

	mustExecute(t, write, map[string]any{"path": "a.txt", "content": "one"})
	mustExecute(t, write, map[string]any{"path": "a.txt", "content": "two"})
	mustExecute(t, edit, map[string]any{"path": "a.txt", "edits": edits("two", "three")})
	want := []FileChange{
		{ToolCallID: "call", Path: path, After: []byte("one")},
		{ToolCallID: "call", Path: path, Before: []byte("one"), Exists: true, After: []byte("two")},
		{ToolCallID: "call", Path: path, Before: []byte("two"), Exists: true, After: []byte("three")},
	}
	if !reflect.DeepEqual(heard, want) {
		t.Errorf("heard %+v", heard)
	}

	refuse = errors.New("The file was not changed.")
	wantError(t, write, map[string]any{"path": "a.txt", "content": "four"}, refuse.Error())
	wantError(t, edit, map[string]any{"path": "a.txt", "edits": edits("three", "four")}, refuse.Error())
	if got := readString(t, path); got != "three" {
		t.Errorf("a refused change: %q", got)
	}
}
