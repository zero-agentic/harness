package websearch

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/html"
)

// answer is a page of the fake web; its type is text/html when empty.
type answer struct {
	status   int
	kind     string
	location string
	body     string
}

// fakeWeb answers requests by address and keeps what was asked.
type fakeWeb struct {
	pages map[string]answer
	mu    sync.Mutex
	asked []*http.Request
}

func (w *fakeWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	w.asked = append(w.asked, r)
	w.mu.Unlock()
	a, ok := w.pages[r.URL.String()]
	if !ok {
		return nil, errors.New("no such host")
	}
	if a.status == 0 {
		a.status = http.StatusOK
	}
	if a.kind == "" {
		a.kind = "text/html; charset=utf-8"
	}
	h := http.Header{"Content-Type": {a.kind}, "Set-Cookie": {"id=1"}}
	if a.location != "" {
		a.status = http.StatusFound
		h.Set("Location", a.location)
	}
	return &http.Response{StatusCode: a.status, Header: h, Body: io.NopCloser(strings.NewReader(a.body)), Request: r}, nil
}

// addresses are what was asked for.
func (w *fakeWeb) addresses() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, r := range w.asked {
		out = append(out, r.URL.String())
	}
	return out
}

func search(t *testing.T, w *fakeWeb, query string) (Results, error) {
	t.Helper()
	return New(&http.Client{Transport: w}).Search(t.Context(), query)
}

func parse(t *testing.T, s string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

const (
	duck = "https://html.duckduckgo.com/html/?q="
	so   = "https://www.so.com/s?q="
	bing = "https://www.bing.com/search?q="
)

// serp is a page of DuckDuckGo with a result for each address.
func serp(title string, addresses ...string) answer {
	var b strings.Builder
	for _, a := range addresses {
		b.WriteString(`<div class="result"><a class="result__a" href="` + a + `">` + title + `</a></div>`)
	}
	return answer{body: b.String()}
}
