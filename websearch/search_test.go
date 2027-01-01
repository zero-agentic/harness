package websearch

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strings"
	"testing"
)

const article = "<html><body><nav>Menu</nav><article><h1>Title</h1><p>The leader is elected after a timeout, and then it sends heartbeats.</p></article></body></html>"

func TestSearchReadsTheFirstPages(t *testing.T) {
	w := &fakeWeb{pages: map[string]answer{"https://p1.example/": {body: article}, "https://p2.example/": {status: 500}}}
	var addresses []string
	for _, n := range []string{"1", "1", "2", "3", "4", "5", "6", "7", "8", "9", "a", "b"} {
		addresses = append(addresses, "https://p"+n+".example/")
	}
	w.pages[duck+"raft+leader"] = serp("Raft", addresses...)
	got, err := search(t, w, " raft\n leader ")
	if err != nil || got.Engine != "DuckDuckGo" || len(got.Results) != MaxResults {
		t.Fatalf("%+v %v", got, err)
	}
	if text := got.Results[0].Text; !strings.Contains(text, "elected after a timeout") || strings.Contains(text, "Menu") {
		t.Errorf("the page: %q", text)
	}
	if got.Results[1].URL != "https://p2.example/" || got.Results[1].Text != "" {
		t.Errorf("a page that failed: %+v", got.Results[1])
	}
	asked := w.addresses()
	slices.Sort(asked)
	if want := []string{duck + "raft+leader", "https://p1.example/", "https://p2.example/", "https://p3.example/", "https://p4.example/", "https://p5.example/"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q", asked)
	}
}

func TestSearchAsksTheNextEngine(t *testing.T) {
	found := answer{body: `<li class="b_algo"><h2><a href="https://b.example/">Raft 共识</a></h2></li>`}
	for name, c := range map[string]struct {
		query string
		pages map[string]answer
		want  []string
	}{
		"after an error":           {"raft", map[string]answer{duck: {status: 403}, bing: found}, []string{duck, bing}},
		"after no results":         {"raft", map[string]answer{duck: {body: "<html></html>"}, bing: found}, []string{duck, bing}},
		"after unrelated results":  {"raft", map[string]answer{duck: serp("Play solitaire", "https://a.example", "https://b.example"), bing: found}, []string{duck, bing}},
		"Chinese goes to 360 also": {"共识", map[string]answer{duck: {body: "<html></html>"}, so: {body: "<html></html>"}, bing: found}, []string{duck, so, bing}},
	} {
		w := &fakeWeb{pages: map[string]answer{}}
		for address, a := range c.pages {
			w.pages[address+url.QueryEscape(c.query)] = a
		}
		got, err := search(t, w, c.query)
		if err != nil || got.Engine != "Bing" || len(got.Results) != 1 {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		var want []string
		for _, address := range c.want {
			want = append(want, address+url.QueryEscape(c.query))
		}
		if asked := w.addresses(); !slices.Equal(asked[:len(asked)-1], want) {
			t.Errorf("%s: asked %q", name, asked)
		}
	}
}

func TestSearchFails(t *testing.T) {
	w := &fakeWeb{pages: map[string]answer{duck + "raft": {status: 403}}}
	_, err := search(t, w, "raft")
	if err == nil || err.Error() != "No search engine answered: DuckDuckGo: HTTP 403; Bing: no such host." {
		t.Errorf("no engine: %v", err)
	}
	w = &fakeWeb{pages: map[string]answer{duck + "raft": {status: 403}, bing + "raft": {body: "<html></html>"}}}
	if got, err := search(t, w, "raft"); err != nil || len(got.Results) != 0 {
		t.Errorf("nothing found: %+v %v", got, err)
	}
	for _, query := range []string{" ", strings.Repeat("长", MaxQuery+1)} {
		if _, err := search(t, w, query); err != ErrQuery {
			t.Errorf("a query of %d bytes: %v", len(query), err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := New(&http.Client{Transport: w}).Search(ctx, "raft"); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

// TestSearchTellsNothingOfThePerson: no cookie is sent or kept, and no site
// hears where the program came from.
func TestSearchTellsNothingOfThePerson(t *testing.T) {
	w := &fakeWeb{pages: map[string]answer{
		duck + "raft":         serp("Raft", "https://a.example/"),
		"https://a.example/":  {location: "https://a.example/2"},
		"https://a.example/2": {body: article},
	}}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	at := &url.URL{Scheme: "https", Host: "a.example"}
	jar.SetCookies(at, []*http.Cookie{{Name: "session", Value: "secret"}})
	got, err := New(&http.Client{Transport: w, Jar: jar}).Search(t.Context(), "raft")
	if err != nil || got.Results[0].Text == "" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, r := range w.asked {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
			t.Errorf("%s hears %v", r.URL, r.Header)
		}
	}
	if len(jar.Cookies(at)) != 1 {
		t.Errorf("the jar has %v", jar.Cookies(at))
	}
}
