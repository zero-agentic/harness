package toolsearch

import (
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/zero-agentic/harness/extensions"
)

// Okapi BM25's constants, and how many times its IDF a term in the name
// counts: the text's part of a term is at most k1+1 times its IDF, so a name
// match beats any number of mentions in the text.
const (
	k1         = 1.2
	b          = 0.75
	nameWeight = 3
)

// document is a tool split into the fields the ranker weighs differently.
type document struct {
	index     int
	name      string
	nameTerms map[string]bool
	// localTerms are those of the name after its last "__", the part models
	// say of an MCP server's tool.
	localTerms map[string]bool
	counts     map[string]int
	length     float64
}

// rank is the indexes of the best matches of query among tools, best first;
// ties keep their order.
//
//   - A tool that matches more of the query's terms ranks above one that
//     matches fewer, whatever their scores.
//   - A term in the name scores more than any number of mentions in the
//     description and the parameters.
//   - A tool whose whole name is in the query gets a bonus worth one more match
//     of every term.
//   - A query that is exactly a tool's name ranks that tool first.
func rank(query string, tools []extensions.ToolInfo, limit int) []int {
	terms := set(tokenize(query))
	if len(terms) == 0 || len(tools) == 0 {
		return nil
	}
	docs := make([]document, len(tools))
	average := 0.0
	for i, t := range tools {
		docs[i] = newDocument(i, t)
		average += docs[i].length / float64(len(tools))
	}
	average = max(average, 1)
	// The terms in order, so that the scores add up the same each time.
	ordered := slices.Sorted(maps.Keys(terms))
	idf, bonus := make([]float64, len(ordered)), 0.0
	for i, term := range ordered {
		frequency := 0.0
		for _, d := range docs {
			if d.nameTerms[term] || d.counts[term] > 0 {
				frequency++
			}
		}
		idf[i] = math.Log(1 + (float64(len(docs))-frequency+0.5)/(frequency+0.5))
		bonus += idf[i]
	}
	type match struct {
		index, covered int
		score          float64
		exact          bool
	}
	var matches []match
	exactQuery := normalizeName(query)
	for _, d := range docs {
		m := match{index: d.index}
		for i, term := range ordered {
			count := float64(d.counts[term])
			weight := count * (k1 + 1) / (count + k1*(1-b+b*d.length/average))
			if d.nameTerms[term] {
				weight += nameWeight
			}
			if weight > 0 {
				m.covered++
			}
			m.score += idf[i] * weight
		}
		if m.covered == 0 {
			continue
		}
		if contains(terms, d.localTerms) {
			m.score += bonus
		}
		name := normalizeName(d.name)
		m.exact = name == exactQuery || strings.HasSuffix(name, "__"+exactQuery)
		matches = append(matches, m)
	}
	slices.SortStableFunc(matches, func(x, y match) int {
		switch {
		case x.exact != y.exact && x.exact:
			return -1
		case x.exact != y.exact:
			return 1
		case x.covered != y.covered:
			return y.covered - x.covered
		case x.score > y.score:
			return -1
		case x.score < y.score:
			return 1
		}
		return 0
	})
	var out []int
	for _, m := range matches[:min(limit, len(matches))] {
		out = append(out, m.index)
	}
	return out
}

func newDocument(index int, t extensions.ToolInfo) document {
	local := t.Name
	if i := strings.LastIndex(local, "__"); i >= 0 {
		local = local[i+2:]
	}
	d := document{index: index, name: t.Name, nameTerms: set(tokenize(t.Name)), localTerms: set(tokenize(local)), counts: map[string]int{}}
	parts := []string{t.Description}
	schemaText(t.Parameters, &parts)
	for _, term := range tokenize(strings.Join(parts, " ")) {
		d.counts[term]++
		d.length++
	}
	return d
}

// schemaText adds the descriptions and the property names of a schema.
func schemaText(s any, parts *[]string) {
	schema, ok := s.(map[string]any)
	if !ok {
		return
	}
	if d, ok := schema["description"].(string); ok {
		*parts = append(*parts, d)
	}
	if properties, ok := schema["properties"].(map[string]any); ok {
		for _, name := range slices.Sorted(maps.Keys(properties)) {
			*parts = append(*parts, name)
			schemaText(properties[name], parts)
		}
	}
	schemaText(schema["items"], parts)
	for _, key := range []string{"anyOf", "oneOf", "allOf"} {
		variants, _ := schema[key].([]any)
		for _, v := range variants {
			schemaText(v, parts)
		}
	}
}

func set(terms []string) map[string]bool {
	out := map[string]bool{}
	for _, t := range terms {
		out[t] = true
	}
	return out
}

// contains reports whether terms hold all of some, which are not none.
func contains(terms, some map[string]bool) bool {
	for t := range some {
		if !terms[t] {
			return false
		}
	}
	return len(some) > 0
}

// stopWords are words a query means nothing by.
var stopWords = set(strings.Fields("a an and are as at be by for from in is it of on or that the this to with"))

// tokenize is the words of text in lower case: split at identifier boundaries,
// without English stop words, in their singular form. Chinese and Japanese,
// written without spaces, come as pairs of characters.
func tokenize(text string) []string {
	var out []string
	rs := []rune(norm.NFC.String(text))
	var word []rune
	end := func() {
		if w := strings.ToLower(string(word)); w != "" && !stopWords[w] {
			out = append(out, singular(w))
		}
		word = nil
	}
	var run []rune
	endRun := func() {
		if len(run) == 1 {
			out = append(out, string(run))
		}
		for i := 1; i < len(run); i++ {
			out = append(out, string(run[i-1:i+1]))
		}
		run = nil
	}
	for i, r := range rs {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) {
			end()
			run = append(run, r)
			continue
		}
		endRun()
		if !unicode.In(r, unicode.L, unicode.M, unicode.N) {
			end()
			continue
		}
		if i > 0 && unicode.IsUpper(r) && len(word) > 0 {
			before := rs[i-1]
			if !unicode.IsUpper(before) || i+1 < len(rs) && unicode.IsLower(rs[i+1]) {
				end()
			}
		}
		word = append(word, r)
	}
	endRun()
	end()
	return out
}

// singular is the plain singular of an English word: "issues" is found by
// "issue", "searches" by "search".
func singular(w string) string {
	switch {
	case strings.IndexFunc(w, func(r rune) bool { return r > unicode.MaxASCII }) >= 0:
		return w
	case len(w) > 4 && strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case len(w) > 4 && slices.ContainsFunc([]string{"ches", "shes", "sses", "xes", "zes"}, func(s string) bool { return strings.HasSuffix(w, s) }):
		return w[:len(w)-2]
	case len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss"):
		return w[:len(w)-1]
	}
	return w
}

// normalizeName is name in lower case, with "_" for what tool names leave
// out: "Dev-Radius" is dev_radius.
func normalizeName(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			return r
		}
		return '_'
	}, strings.ToLower(strings.TrimSpace(name)))
}
