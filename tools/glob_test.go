package tools

import (
	"slices"
	"strings"
	"testing"
)

// The expected values come from minimatch 11.0.9 with noext: true.

func TestMinimatch(t *testing.T) {
	cases := []struct {
		pattern string
		o       minimatchOptions
		path    string
		kind    matchKind
		want    bool
	}{
		{"*.ts", minimatchOptions{dot: true}, "a.ts", matchWhole, true},
		{"*.ts", minimatchOptions{dot: true}, ".a.ts", matchWhole, true},
		{"*.ts", minimatchOptions{}, ".a.ts", matchWhole, false},
		{"src/**/*.ts", minimatchOptions{dot: true}, "src/a.ts", matchWhole, true},
		{"src/**/*.ts", minimatchOptions{dot: true}, "src/x/y/a.ts", matchWhole, true},
		{"src/**/*.ts", minimatchOptions{dot: true}, "pkg/src/a.ts", matchWhole, false},
		{"src/**", minimatchOptions{dot: true}, "src", matchWhole, false},
		{"src/**", minimatchOptions{dot: true}, "src/a", matchWhole, true},
		{"src/**", minimatchOptions{dot: true}, "src/a/b", matchWhole, true},
		{"src/**/*", minimatchOptions{dot: true}, "src", matchWhole, false},
		{"src/**/*", minimatchOptions{dot: true}, "src/a", matchWhole, true},
		{"src/**/*", minimatchOptions{dot: true}, "src/a/b", matchWhole, true},
		{"{src,some}/**/[et]*.spec.ts", minimatchOptions{dot: true}, "src/e.spec.ts", matchWhole, true},
		{"{src,some}/**/[et]*.spec.ts", minimatchOptions{dot: true}, "some/x/t1.spec.ts", matchWhole, true},
		{"{src,some}/**/[et]*.spec.ts", minimatchOptions{dot: true}, "src/a.spec.ts", matchWhole, false},
		{"{src,some}/**/[et]*.spec.ts", minimatchOptions{dot: true}, "other/e.spec.ts", matchWhole, false},
		{"src/[!x]&b (1).ts", minimatchOptions{dot: true}, "src/a&b (1).ts", matchWhole, true},
		{"src/[!x]&b (1).ts", minimatchOptions{dot: true}, "src/x&b (1).ts", matchWhole, false},
		{"src/\\*.ts", minimatchOptions{dot: true}, "src/*.ts", matchWhole, true},
		{"src/\\*.ts", minimatchOptions{dot: true}, "src/a.ts", matchWhole, false},
		{"src/a.ts", minimatchOptions{dot: true, nocase: true}, "src/A.ts", matchWhole, true},
		{"src/a.ts", minimatchOptions{dot: true}, "src/A.ts", matchWhole, false},
		{"/tmp/p/lib/*.ts", minimatchOptions{dot: true}, "/tmp/p/lib/b.ts", matchWhole, true},
		{"/tmp/p/lib/*.ts", minimatchOptions{dot: true}, "tmp/p/lib/b.ts", matchWhole, false},
		{"**/node_modules/**", minimatchOptions{dot: true}, "a/node_modules/b", matchWhole, true},
		{"**/node_modules/**", minimatchOptions{dot: true}, "node_modules/b", matchWhole, true},
		{"**/node_modules/**", minimatchOptions{dot: true}, "a/node_modules", matchWhole, false},
		{"src/**/*.ts", minimatchOptions{dot: true}, "src", matchPrefix, true},
		{"src/**/*.ts", minimatchOptions{dot: true}, "src/x", matchPrefix, true},
		{"src/**/*.ts", minimatchOptions{dot: true}, "lib", matchPrefix, false},
		{"a/b/*.ts", minimatchOptions{dot: true}, "a", matchPrefix, true},
		{"a/b/*.ts", minimatchOptions{dot: true}, "a/b", matchPrefix, true},
		{"a/b/*.ts", minimatchOptions{dot: true}, "c", matchPrefix, false},
		{"a/b/*.ts", minimatchOptions{dot: true}, "a/c", matchPrefix, false},
		{"a/b/*.ts", minimatchOptions{dot: true}, "a/b/c/d", matchPrefix, false},
		{"**/build", minimatchOptions{dot: true, nobrace: true}, "build", matchWhole, true},
		{"**/build", minimatchOptions{dot: true, nobrace: true}, "a/b/build", matchWhole, true},
		{"**/build", minimatchOptions{dot: true, nobrace: true}, "a/build/x", matchWhole, false},
		{"**/build", minimatchOptions{dot: true, nobrace: true}, ".a/build", matchWhole, true},
		{"build/**", minimatchOptions{dot: true, nobrace: true}, "build/x/y", matchWhole, true},
		{"build/**", minimatchOptions{dot: true, nobrace: true}, "build", matchWhole, false},
		{"build/**", minimatchOptions{dot: true, nobrace: true}, "a/build/x", matchWhole, false},
		{"{a,b}", minimatchOptions{dot: true, nobrace: true}, "a", matchWhole, false},
		{"{a,b}", minimatchOptions{dot: true, nobrace: true}, "{a,b}", matchWhole, true},
		{"*", minimatchOptions{}, ".a", matchWhole, false},
		{".*", minimatchOptions{}, ".a", matchWhole, true},
		{"a/*", minimatchOptions{}, "a/.b", matchWhole, false},
		{"**", minimatchOptions{}, ".a/b", matchWhole, false},
		{"**/b", minimatchOptions{}, "x/.a/b", matchWhole, false},
		{"?a", minimatchOptions{}, ".a", matchWhole, false},
		{"[.]a", minimatchOptions{}, ".a", matchWhole, true},
		{"*", minimatchOptions{dot: true}, ".", matchWhole, false},
		{"*", minimatchOptions{dot: true}, "..", matchWhole, false},
		{"**", minimatchOptions{dot: true}, "a/../b", matchWhole, false},
		{".*", minimatchOptions{dot: true}, "..", matchWhole, false},
		{"a/./b", minimatchOptions{}, "a/./b", matchWhole, true},
		{"a/./b", minimatchOptions{}, "a/b", matchWhole, false},
		{"a/../b", minimatchOptions{}, "b", matchWhole, true},
		{"a/../b", minimatchOptions{}, "a/../b", matchWhole, false},
		{"../*", minimatchOptions{}, "../a", matchWhole, true},
		{"!*.ts", minimatchOptions{}, "a.ts", matchWhole, false},
		{"!*.ts", minimatchOptions{}, "a.js", matchWhole, true},
		{"!!*.ts", minimatchOptions{}, "a.ts", matchWhole, true},
		{"!a", minimatchOptions{nonegate: true}, "!a", matchWhole, true},
		{"!a", minimatchOptions{nonegate: true}, "b", matchWhole, false},
		{"#a", minimatchOptions{}, "#a", matchWhole, false},
		{"#a", minimatchOptions{nocomment: true}, "#a", matchWhole, true},
		{"!#a", minimatchOptions{}, "b", matchWhole, true},
		{"", minimatchOptions{}, "", matchWhole, true},
		{"", minimatchOptions{}, "a", matchWhole, false},
		{"[a-c]x", minimatchOptions{}, "bx", matchWhole, true},
		{"[a-c]x", minimatchOptions{}, "dx", matchWhole, false},
		{"[!a-c]", minimatchOptions{}, "d", matchWhole, true},
		{"[^a]", minimatchOptions{}, "a", matchWhole, false},
		{"[[:alpha:]]", minimatchOptions{}, "é", matchWhole, true},
		{"[[:alpha:]]", minimatchOptions{}, "1", matchWhole, false},
		{"[[:digit:]]*", minimatchOptions{}, "1a", matchWhole, true},
		{"[[:upper:][:digit:]]", minimatchOptions{}, "Q", matchWhole, true},
		{"[![:space:]]", minimatchOptions{}, " ", matchWhole, false},
		{"[\\]]", minimatchOptions{}, "]", matchWhole, true},
		{"[z-a]", minimatchOptions{}, "z", matchWhole, false},
		{"[a-]", minimatchOptions{}, "-", matchWhole, true},
		{"[", minimatchOptions{}, "[", matchWhole, true},
		{"[]]", minimatchOptions{}, "]", matchWhole, true},
		{"[A-C]", minimatchOptions{nocase: true}, "b", matchWhole, true},
		{"É*", minimatchOptions{nocase: true}, "été", matchWhole, true},
		{"?", minimatchOptions{}, "é", matchWhole, true},
		{"??", minimatchOptions{}, "é", matchWhole, false},
		{"a?c", minimatchOptions{}, "a/c", matchWhole, false},
		{"a*", minimatchOptions{}, "a", matchWhole, true},
		{"a/**/b", minimatchOptions{}, "a/b", matchWhole, true},
		{"a/**/b", minimatchOptions{}, "a/x/y/b", matchWhole, true},
		{"a/**/b", minimatchOptions{}, "a/.x/b", matchWhole, false},
		{"a/**/b", minimatchOptions{dot: true}, "a/.x/b", matchWhole, true},
		{"a/**/b/**/c", minimatchOptions{}, "a/b/x/b/c", matchWhole, true},
		{"a/*", minimatchOptions{}, "a/b/", matchWhole, true},
		{"a/*/", minimatchOptions{}, "a/b", matchWhole, false},
		{"a/**/*", minimatchOptions{}, "a/b/", matchWhole, true},
		{"a/*", minimatchOptions{}, "a/", matchWhole, false},
		{"a/b", minimatchOptions{}, "a//b", matchWhole, true},
		{"a/*", minimatchOptions{}, "/a/b", matchWhole, false},
		{"a/**/b", minimatchOptions{noglobstar: true}, "a/x/y/b", matchWhole, false},
		{"a/**/b", minimatchOptions{noglobstar: true}, "a/x/b", matchWhole, true},
		{"*.ts", minimatchOptions{matchBase: true}, "a/b/c.ts", matchWhole, true},
		{"a/*.ts", minimatchOptions{matchBase: true}, "x/a/b.ts", matchWhole, false},
		{"a{b,c}d", minimatchOptions{}, "acd", matchWhole, true},
		{"{1..3}", minimatchOptions{}, "2", matchWhole, true},
		{"{01..03}", minimatchOptions{}, "02", matchWhole, true},
		{"{01..03}", minimatchOptions{}, "2", matchWhole, false},
		{"f{1..200000}", minimatchOptions{}, "f150000", matchWhole, true},
		{"f{1..200000}", minimatchOptions{}, "f0150000", matchWhole, false},
		{"{{1..200}}", minimatchOptions{}, "{5}", matchWhole, true},
		{"{-150..150}", minimatchOptions{}, "-42", matchWhole, true},
		{"/a/*", minimatchOptions{}, "/", matchPrefix, true},
		{"**/x/*.ts", minimatchOptions{}, "a/b", matchPrefix, true},
		{"a/b/c", minimatchOptions{}, "a/x", matchPrefix, false},
		{"!a/b/*", minimatchOptions{}, "a", matchPrefix, false},
	}
	for _, c := range cases {
		if got := newMinimatch(c.pattern, c.o).matchAs(c.kind, c.path); got != c.want {
			t.Errorf("%q %+v match(%q) as %v = %v, want %v", c.pattern, c.o, c.path, c.kind, got, c.want)
		}
	}
}

func TestMinimatchLimits(t *testing.T) {
	deepPath := strings.Repeat("a/", 201) + "x"
	if newMinimatch(strings.Repeat("**/a/", 201)+"**", minimatchOptions{}).match(deepPath) {
		t.Error("201 body sections matched past the recursion limit")
	}
	if !newMinimatch(strings.Repeat("**/a/", 199)+"**", minimatchOptions{}).match(deepPath) {
		t.Error("199 body sections did not match")
	}
	long := newMinimatch(strings.Repeat("a", 64*1024+1), minimatchOptions{})
	if long.match(strings.Repeat("a", 64*1024+1)) || long.leadsTo("/") {
		t.Error("a pattern over 64K matched")
	}
}

func TestBraceExpand(t *testing.T) {
	cases := []struct {
		pattern string
		want    []string
	}{
		{"a{b,c}d", []string{"abd", "acd"}},
		{"{1..3}", []string{"1", "2", "3"}},
		{"{a..c}", []string{"a", "b", "c"}},
		{"{01..03}", []string{"01", "02", "03"}},
		{"a{,b}", []string{"a", "ab"}},
		{"{a,{b,c}}", []string{"a", "b", "c"}},
		{"a{b,c{d,e}f}g", []string{"abg", "acdfg", "acefg"}},
		{"{a", []string{"{a"}},
		{"a}b", []string{"a}b"}},
		{"\\{a,b}", []string{"{a,b}"}},
		{"\\\\{a,b}", []string{"\\\\a", "\\\\b"}},
		{"{1..10..3}", []string{"1", "4", "7", "10"}},
		{"{3..1}", []string{"3", "2", "1"}},
		{"{a..e..2}", []string{"a", "c", "e"}},
		{"{-2..2}", []string{"-2", "-1", "0", "1", "2"}},
		{"{-05..3}", []string{"-05", "-04", "-03", "-02", "-01", "000", "001", "002", "003"}},
		{"a{b}c", []string{"a{b}c"}},
		{"${a,b}", []string{"${a,b}"}},
		{"{a},b}", []string{"a}", "b"}},
		{"{},a}b", []string{"{},a}b"}},
		{"a{},b}c", []string{"a}c", "abc"}},
		{"{,}", []string{}},
		{"{a,}", []string{"a"}},
		{"{x,y}{1,2}", []string{"x1", "x2", "y1", "y2"}},
		{"{X..b}", []string{"X", "Y", "Z", "[", "", "]", "^", "_", "`", "a", "b"}},
		{"{{a,b}}", []string{"{a}", "{b}"}},
		{"a/{b,c}/d", []string{"a/b/d", "a/c/d"}},
		{"{a,b}", []string{"a", "b"}},
	}
	for _, c := range cases {
		if got := braceExpand(c.pattern, minimatchOptions{}); !slices.Equal(got, c.want) {
			t.Errorf("braceExpand(%q) = %q, want %q", c.pattern, got, c.want)
		}
	}
	if got := braceExpand("{a,b}", minimatchOptions{nobrace: true}); !slices.Equal(got, []string{"{a,b}"}) {
		t.Errorf("nobrace: %q", got)
	}
	sizes := []struct {
		pattern string
		want    int
	}{
		{"{1..200000}", 100000},
		{strings.Repeat("{a,b}", 20), 100000},
		{strings.Repeat("{", 1100) + "a,b" + strings.Repeat("}", 1100), 1},
	}
	for _, c := range sizes {
		if got := len(braceExpand(c.pattern, minimatchOptions{})); got != c.want {
			t.Errorf("len(braceExpand(%.20q...)) = %d, want %d", c.pattern, got, c.want)
		}
	}
}
