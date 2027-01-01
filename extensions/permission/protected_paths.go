package permission

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/zero-agentic/harness/tools"
)

// ProtectedPaths are places an app's rules single out. Paths compare as names
// do on APFS and NTFS: with their case folded, in NFC.
type ProtectedPaths struct {
	roots []protectedRoot
	names []string
}

// protectedRoot is a protected file or folder. A system may have more than one
// path to it without a link, as macOS has below /System/Volumes/Data and
// Windows through a share, so info tells it again.
type protectedRoot struct {
	key, name string
	info      os.FileInfo
}

// NewProtectedPaths are the files and folders roots, with what the folders
// hold, and every file or folder whose name matches one of names (as
// filepath.Match).
func NewProtectedPaths(roots, names []string) *ProtectedPaths {
	p := &ProtectedPaths{}
	for _, r := range roots {
		r = tools.RealPath(r)
		info, _ := os.Stat(r)
		p.roots = append(p.roots, protectedRoot{key: pathKey(r), name: nameKey(r), info: info})
	}
	for _, n := range names {
		p.names = append(p.names, pathKey(n))
	}
	return p
}

// Holds reports whether path, a real one (tools.RealPath), is protected.
func (p *ProtectedPaths) Holds(path string) bool {
	key := pathKey(path)
	for _, root := range p.roots {
		if within(key, root.key) {
			return true
		}
	}
	for ; ; path = filepath.Dir(path) {
		name := nameKey(path)
		for _, pattern := range p.names {
			if ok, _ := filepath.Match(pattern, name); ok {
				return true
			}
		}
		for _, root := range p.roots {
			if root.info == nil || root.name != name {
				continue
			}
			if info, err := os.Stat(path); err == nil && os.SameFile(info, root.info) {
				return true
			}
		}
		if filepath.Dir(path) == path {
			return false
		}
	}
}

// nameKey is the last part of path as names compare, without what Windows
// takes for the same name: a stream, and dots and spaces at its end.
func nameKey(path string) string {
	name, _, _ := strings.Cut(filepath.Base(path), ":")
	return pathKey(strings.TrimRight(name, ". "))
}

// within reports whether path is root or below it.
func within(path, root string) bool {
	if path == root {
		return true
	}
	if !strings.HasSuffix(root, string(filepath.Separator)) {
		root += string(filepath.Separator)
	}
	return strings.HasPrefix(path, root)
}

// pathKey is path as names compare. A Caser is not for several goroutines.
func pathKey(path string) string { return cases.Fold().String(norm.NFC.String(path)) }
