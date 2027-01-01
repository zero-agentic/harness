package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTargetOf: a call's target is the real path of what the tool reaches.
func TestTargetOf(t *testing.T) {
	dir := tempDir(t)
	writeFiles(t, dir, map[string]string{"real/a.txt": ""})
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(dir, "real", "a.txt")
	for _, c := range []struct {
		name string
		path any
		want Target
	}{
		{"read", "link/a.txt", Target{Path: real}},
		{"write", "link/a.txt", Target{Path: real, Writes: true}},
		{"edit", real, Target{Path: real, Writes: true}},
		{"write", "link/new/b.txt", Target{Path: filepath.Join(dir, "real", "new", "b.txt"), Writes: true}},
		{"ls", nil, Target{Path: dir}},
		{"grep", "link", Target{Path: filepath.Join(dir, "real")}},
		{"find", "link/../real", Target{Path: filepath.Join(dir, "real")}},
	} {
		got, ok, err := TargetOf(c.name, map[string]any{"path": c.path}, dir)
		if err != nil || !ok || got != c.want {
			t.Errorf("%s %v: %+v %v %v, want %+v", c.name, c.path, got, ok, err, c.want)
		}
	}
	if _, ok, err := TargetOf("web_search", map[string]any{"path": "x"}, dir); ok || err != nil {
		t.Errorf("another tool: %v %v", ok, err)
	}
}
