package permission

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProtectedPaths(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "real", "keys"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	p := NewProtectedPaths([]string{filepath.Join(dir, "link", "keys"), filepath.Join(dir, ".netrc"), filepath.Join(dir, "Caf\u00e9")}, []string{".env", ".env.*", "*.pem"})
	for path, want := range map[string]bool{
		"real/keys":        true,
		"real/keys/id":     true,
		"real/keys2":       false,
		"real":             false,
		".netrc":           true,
		".NETRC":           true,
		"cafe\u0301/a.txt": true,
		"x/.env":           true,
		"x/.Env.local":     true,
		"x/.environment":   false,
		"x/server.PEM":     true,
		"x/pem":            false,
		"bundle.pem/a.txt": true,
	} {
		if got := p.Holds(filepath.Join(dir, filepath.FromSlash(path))); got != want {
			t.Errorf("%q: %v", path, got)
		}
	}
	if !NewProtectedPaths([]string{filepath.VolumeName(dir) + string(filepath.Separator)}, nil).Holds(dir) {
		t.Error("the root holds everything")
	}
}

// TestProtectedPathsByAnotherPath: a folder is told by what it is, where the
// system has a second path to it that is no link.
func TestProtectedPathsByAnotherPath(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join("/System/Volumes/Data", dir)
	if _, err := os.Stat(other); err != nil {
		t.Skip("this system has one path to a folder")
	}
	for _, name := range []string{"secret", "open"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := NewProtectedPaths([]string{filepath.Join(dir, "secret")}, nil)
	if !p.Holds(filepath.Join(other, "secret", "new.txt")) || p.Holds(filepath.Join(other, "open", "new.txt")) {
		t.Error("the other path is not told")
	}
}
