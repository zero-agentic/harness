// Package websearch searches the web without an API key: it reads the result
// pages of search engines, then the text of the first results. It opens no
// address but those of the engines and the ones they answer with.
package websearch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// The limits of a search: the characters of a query, the results it gives, how
// many of them are opened, and the characters of each page's text.
const (
	MaxQuery   = 300
	MaxResults = 10
	MaxPages   = 5
	MaxText    = 4000
)

// engineTime and pageTime are how long an engine and a result's page may take.
const (
	engineTime = 15 * time.Second
	pageTime   = 10 * time.Second
)

// ErrQuery is the error of a query that is empty or longer than MaxQuery.
var ErrQuery = fmt.Errorf("The query must have between 1 and %d characters.", MaxQuery)

// Result is a page an engine found.
type Result struct {
	Title   string
	URL     string
	Snippet string
	// Text is the page's text, or the parts of a long one that share the most
	// words with the query; empty when the page was not read.
	Text string
}

// Results are what a search found, in the engine's order.
type Results struct {
	// Engine is the name of the one that found them.
	Engine  string
	Results []Result
}

// Client searches the web.
type Client struct{ web *http.Client }

// New is a Client that reaches the web through web, without its cookies. A
// name may stand for an address of the person's own network, which only web can
// tell as it connects: an app whose users are to be safe from that refuses such
// addresses in its dialer.
func New(web *http.Client) *Client {
	own := *web
	own.Jar = nil
	own.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errors.New("too many redirects")
		}
		if !isPublic(r.URL) {
			return errNotPublic
		}
		// Where the person came from is none of the next site's business.
		r.Header.Del("Referer")
		return nil
	}
	return &Client{web: &own}
}

// Search asks the engines, one after the other until one finds something, and
// reads the first MaxPages of at most MaxResults results. Nothing found is no
// error; that no engine answered is.
func (c *Client) Search(ctx context.Context, query string) (Results, error) {
	query = strings.Join(strings.Fields(query), " ")
	if query == "" || utf8.RuneCountInString(query) > MaxQuery {
		return Results{}, ErrQuery
	}
	var failed []string
	answered := false
	for _, e := range engines {
		if e.han && !strings.ContainsFunc(query, isHan) {
			continue
		}
		found, err := c.ask(ctx, e, query)
		if ctx.Err() != nil {
			return Results{}, context.Cause(ctx)
		}
		if err != nil {
			failed = append(failed, e.name+": "+err.Error())
			continue
		}
		answered = true
		if len(found) > 0 {
			c.read(ctx, query, found[:min(MaxPages, len(found))])
			if ctx.Err() != nil {
				return Results{}, context.Cause(ctx)
			}
			return Results{Engine: e.name, Results: found}, nil
		}
	}
	if !answered {
		return Results{}, fmt.Errorf("No search engine answered: %s.", strings.Join(failed, "; "))
	}
	return Results{}, nil
}

// ask is what e finds. An engine that takes the program for a robot answers
// with no results, or with some that have nothing to do with the query.
func (c *Client) ask(ctx context.Context, e engine, query string) ([]Result, error) {
	ctx, cancel := context.WithTimeout(ctx, engineTime)
	defer cancel()
	p, err := c.get(ctx, e.address+url.QueryEscape(query), query)
	if err != nil {
		return nil, err
	}
	var out []Result
	seen := map[string]bool{}
	for _, r := range e.results(p.doc) {
		u, err := p.url.Parse(r.URL)
		if err != nil {
			continue
		}
		u = e.target(u)
		if u == nil || !isPublic(u) || seen[u.String()] || r.Title == "" {
			continue
		}
		r.URL = u.String()
		seen[r.URL] = true
		if out = append(out, r); len(out) == MaxResults {
			break
		}
	}
	terms, related := termsOf(query), 0
	for _, r := range out {
		if shared(terms, r.Title+" "+r.Snippet) > 0 {
			related++
		}
	}
	if len(terms) > 0 && related*3 < len(out) {
		return nil, errors.New("it answered with unrelated results")
	}
	return out, nil
}

// read fills in the text of results, together. A page that fails has none.
func (c *Client) read(ctx context.Context, query string, results []Result) {
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, pageTime)
			defer cancel()
			results[i].Text, _ = c.article(ctx, results[i].URL, query)
		})
	}
	wg.Wait()
}

// termsOf are the words of a text to compare by, in lower case; Chinese and
// Japanese, written without spaces, count by pairs of characters.
func termsOf(text string) []string {
	var out []string
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.In(r, unicode.L, unicode.M, unicode.N) }) {
		rs := []rune(word)
		if len(rs) < 2 {
			continue
		}
		if !slices.ContainsFunc(rs, isHan) {
			out = append(out, word)
			continue
		}
		for i := 1; i < len(rs); i++ {
			out = append(out, string(rs[i-1:i+1]))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// shared is how many of terms text holds.
func shared(terms []string, text string) int {
	text = strings.ToLower(text)
	n := 0
	for _, t := range terms {
		if strings.Contains(text, t) {
			n++
		}
	}
	return n
}

func isHan(r rune) bool { return unicode.Is(unicode.Han, r) }
