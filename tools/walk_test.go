package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSearchesSkip: grep and find leave out what Skip reports by its real
// path, and say so.
func TestSearchesSkip(t *testing.T) {
	dir := tempDir(t)
	writeFiles(t, dir, map[string]string{"real/open.txt": "word", "real/secret/key.txt": "word", "real/hidden.txt": "word", "secret/only.txt": "word"})
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	secret := map[string]bool{filepath.Join(dir, "real", "secret"): true, filepath.Join(dir, "real", "hidden.txt"): true, filepath.Join(dir, "secret", "only.txt"): true}
	skip := func(path string) bool { return secret[path] }
	grep := NewGrepToolDefinition(dir, GrepToolOptions{Skip: skip})
	find := NewFindToolDefinition(dir, FindToolOptions{Skip: skip})

	const two, one = "[2 protected files or folders were left out]", "[1 protected file or folder was left out]"
	if got := mustExecute(t, grep, map[string]any{"pattern": "word", "path": "link"}).Text(); got != "open.txt:1: word\n\n"+two {
		t.Errorf("grep: %q", got)
	}
	if got := mustExecute(t, find, map[string]any{"pattern": "*.txt", "path": "link"}).Text(); got != "open.txt\n\n"+two {
		t.Errorf("find: %q", got)
	}
	if got := mustExecute(t, grep, map[string]any{"pattern": "word", "path": "secret"}).Text(); got != "No matches found\n\n"+one {
		t.Errorf("grep of nothing else: %q", got)
	}
	if got := mustExecute(t, find, map[string]any{"pattern": "*.txt", "path": "secret"}).Text(); got != "No files found matching pattern\n\n"+one {
		t.Errorf("find of nothing else: %q", got)
	}
}
