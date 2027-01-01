package harness

import (
	"errors"
	"go/build"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// layers are the packages under harness and the ones of them each imports.
var layers = map[string][]string{
	".":                     nil,
	"golden":                nil,
	"frontmatter":           nil,
	"schema":                nil,
	"ai":                    {"schema"},
	"ai/api":                {"ai"},
	"ai/api/apitest":        nil,
	"ai/providers":          {"ai", "ai/api"},
	"models":                {"ai", "ai/providers"},
	"usage":                 {"ai"},
	"agent":                 {"ai"},
	"session":               {"ai", "agent"},
	"compaction":            {"ai", "agent"},
	"skills":                {"frontmatter", "ai"},
	"extensions":            {"ai", "agent", "session", "models"},
	"runtime":               {"ai", "agent", "session", "compaction", "extensions", "models", "usage"},
	"images":                nil,
	"documents":             nil,
	"websearch":             nil,
	"tools":                 {"ai", "agent", "extensions", "images", "schema", "websearch"},
	"extensions/permission": {"extensions", "tools"},
	"extensions/toolsearch": {"agent", "extensions", "session"},
}

// testLayers are what a package's tests import besides its layers and golden.
var testLayers = map[string][]string{
	"ai/api":                {"ai/api/apitest"},
	"agent":                 {"ai/providers"},
	"session":               {"ai/providers", "ai/api/apitest"},
	"extensions/permission": {"agent"},
}

// thirdParty are the imports from outside the standard library and harness.
var thirdParty = map[string][]string{
	"frontmatter":           {"go.yaml.in/yaml/v3"},
	"skills":                {"go.yaml.in/yaml/v3"},
	"schema":                {"golang.org/x/text/unicode/norm"},
	"tools":                 {"golang.org/x/text/unicode/norm"},
	"images":                {"golang.org/x/image/bmp", "golang.org/x/image/draw", "golang.org/x/image/webp"},
	"extensions/permission": {"golang.org/x/text/cases", "golang.org/x/text/unicode/norm"},
	"extensions/toolsearch": {"golang.org/x/text/unicode/norm"},
	"documents": {"github.com/klippa-app/go-pdfium", "github.com/klippa-app/go-pdfium/errors", "github.com/klippa-app/go-pdfium/references",
		"github.com/klippa-app/go-pdfium/requests", "github.com/klippa-app/go-pdfium/webassembly", "github.com/tetratelabs/wazero",
		"github.com/tetratelabs/wazero/api", "github.com/tetratelabs/wazero/experimental", "github.com/xuri/excelize/v2"},
	"websearch": {"codeberg.org/readeck/go-readability/v2", "golang.org/x/net/html", "golang.org/x/net/html/atom", "golang.org/x/net/html/charset"},
}

func TestImports(t *testing.T) {
	const own = "github.com/zero-agentic/harness/"
	seen := map[string]bool{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if d.Name() == "testdata" {
			return filepath.SkipDir
		}
		pkg, err := build.ImportDir(path, 0)
		if _, ok := errors.AsType[*build.NoGoError](err); ok {
			return nil
		}
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(path)
		allowed, ok := layers[dir]
		if !ok {
			t.Errorf("%s is not in layers", dir)
			return nil
		}
		seen[dir] = true
		check := func(imports, allowed []string) {
			for _, p := range imports {
				if first, _, _ := strings.Cut(p, "/"); !strings.Contains(first, ".") {
					continue
				}
				if rest, ours := strings.CutPrefix(p, own); ours && slices.Contains(allowed, rest) {
					continue
				}
				if !slices.Contains(thirdParty[dir], p) {
					t.Errorf("%s imports %s", dir, p)
				}
			}
		}
		tests := slices.Concat(allowed, testLayers[dir], []string{"golden"})
		check(pkg.Imports, allowed)
		check(pkg.TestImports, tests)
		check(pkg.XTestImports, append(tests, dir))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir := range layers {
		if !seen[dir] {
			t.Errorf("layers lists %s, which is no package", dir)
		}
	}
}
