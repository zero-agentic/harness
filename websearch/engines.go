package websearch

import (
	"encoding/base64"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// engine is a search engine whose result page is read.
type engine struct {
	name string
	// address is the result page's, up to the query.
	address string
	// han says that the engine is asked only for queries with Chinese
	// characters.
	han bool
	// results are the results of a page, without its ads, and target is where
	// a result's link leads, nil for none of the web.
	results func(doc *html.Node) []Result
	target  func(link *url.URL) *url.URL
}

// engines are in the order they are asked.
var engines = []engine{
	{name: "DuckDuckGo", address: "https://html.duckduckgo.com/html/?q=", results: duckDuckGoResults, target: duckDuckGoTarget},
	{name: "360", address: "https://www.so.com/s?q=", han: true, results: so360Results, target: so360Target},
	{name: "Bing", address: "https://www.bing.com/search?q=", results: bingResults, target: bingTarget},
}

func duckDuckGoResults(doc *html.Node) []Result {
	var out []Result
	for _, n := range all(doc, is(0, "result")) {
		link := first(n, is(atom.A, "result__a"))
		if link == nil || hasClass(n, "result--ad") {
			continue
		}
		out = append(out, Result{Title: textOf(link), URL: attr(link, "href"), Snippet: textOf(first(n, is(0, "result__snippet")))})
	}
	return out
}

// duckDuckGoTarget reads the address out of DuckDuckGo's redirect.
func duckDuckGoTarget(u *url.URL) *url.URL {
	if !isHost(u, "duckduckgo.com") {
		return u
	}
	return parsed(u.Query().Get("uddg"))
}

func so360Results(doc *html.Node) []Result {
	var out []Result
	for _, n := range all(doc, is(atom.Li, "res-list")) {
		title := first(n, is(atom.H3, "res-title"))
		if title == nil {
			continue
		}
		link := first(title, is(atom.A, ""))
		if link == nil {
			continue
		}
		snippet := textOf(first(n, func(n *html.Node) bool { return attr(n, "data-result-summary") != "" }))
		for _, class := range []string{"res-desc", "res-rich"} {
			if snippet == "" {
				snippet = textOf(first(n, is(0, class)))
			}
		}
		out = append(out, Result{Title: textOf(link), URL: attr(link, "data-mdurl"), Snippet: snippet})
	}
	return out
}

func so360Target(u *url.URL) *url.URL {
	if isHost(u, "so.com") {
		return nil
	}
	return u
}

func bingResults(doc *html.Node) []Result {
	var out []Result
	for _, n := range all(doc, is(atom.Li, "b_algo")) {
		title := first(n, is(atom.H2, ""))
		if title == nil {
			continue
		}
		link := first(title, is(atom.A, ""))
		if link == nil {
			continue
		}
		snippet := ""
		if caption := first(n, is(0, "b_caption")); caption != nil {
			snippet = textOf(first(caption, is(atom.P, "")))
		}
		out = append(out, Result{Title: textOf(link), URL: attr(link, "href"), Snippet: snippet})
	}
	return out
}

// bingTarget reads the address out of Bing's redirect: "a1", then base64.
func bingTarget(u *url.URL) *url.URL {
	if !isHost(u, "bing.com") {
		return u
	}
	coded, ok := strings.CutPrefix(u.Query().Get("u"), "a1")
	if !ok {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(coded, "="))
	if err != nil {
		return nil
	}
	return parsed(string(b))
}

// isHost reports whether u is on domain or below it.
func isHost(u *url.URL, domain string) bool {
	host := strings.ToLower(u.Hostname())
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func parsed(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		return nil
	}
	return u
}

// is matches an element of tag with class; 0 is every tag, an empty class
// every class.
func is(tag atom.Atom, class string) func(*html.Node) bool {
	return func(n *html.Node) bool {
		return (tag == 0 || n.DataAtom == tag) && (class == "" || hasClass(n, class))
	}
}

func hasClass(n *html.Node, class string) bool {
	for c := range strings.FieldsSeq(attr(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// all are the elements below n that match says, in order.
func all(n *html.Node, match func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && match(d) {
			out = append(out, d)
		}
	}
	return out
}

// first is the first element below n that match says, or nil.
func first(n *html.Node, match func(*html.Node) bool) *html.Node {
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && match(d) {
			return d
		}
	}
	return nil
}

// textOf is the text in n on one line; empty for nil.
func textOf(n *html.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
