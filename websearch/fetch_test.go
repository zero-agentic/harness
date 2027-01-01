package websearch

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestPagesInsideTheNetwork: neither a result nor a redirect leads into the
// person's own network.
func TestPagesInsideTheNetwork(t *testing.T) {
	w := &fakeWeb{pages: map[string]answer{
		duck + "raft":              serp("Raft", "http://192.168.1.1/admin", "https://a.example/"),
		"https://a.example/":       {location: "http://127.0.0.1:8080/"},
		"http://127.0.0.1:8080/":   {body: article},
		"http://192.168.1.1/admin": {body: article},
	}}
	got, err := search(t, w, "raft")
	if err != nil || len(got.Results) != 1 || got.Results[0].Text != "" {
		t.Errorf("%+v %v", got, err)
	}
	if want := []string{duck + "raft", "https://a.example/"}; !slices.Equal(w.addresses(), want) {
		t.Errorf("asked %q", w.addresses())
	}
}

func TestIsPublic(t *testing.T) {
	for address, want := range map[string]bool{
		"https://example.com/a":         true,
		"http://example.com:8080":       true,
		"https://8.8.8.8":               true,
		"https://例子.中国":                 true,
		"ftp://example.com":             false,
		"file:///etc/passwd":            false,
		"https://me:secret@example.com": false,
		"http://localhost":              false,
		"http://router":                 false,
		"http://nas.local":              false,
		"http://nas.Local.":             false,
		"http://10.0.0.1":               false,
		"http://100.64.0.1":             false,
		"http://169.254.169.254":        false,
		"http://[::1]":                  false,
		"http://[::ffff:10.0.0.1]":      false,
		"http://127.1":                  false,
		"http://2130706433":             false,
		"http://0x7f.0x1":               false,
		"http:///x":                     false,
	} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if got := isPublic(u); got != want {
			t.Errorf("%s: %v", address, got)
		}
	}
}

// TestPageTypes: only pages are read, in their own encoding, and not beyond
// the limit.
func TestPageTypes(t *testing.T) {
	w := &fakeWeb{pages: map[string]answer{
		"https://gbk.example/":   {kind: "text/html; charset=gbk", body: "<article><p>" + strings.Repeat("\xc4\xe3\xba\xc3", 20) + "</p></article>"},
		"https://pdf.example/":   {kind: "application/pdf", body: "%PDF"},
		"https://large.example/": {body: "<article><p>start " + strings.Repeat("x ", maxPageBytes) + "</p><p>beyond</p></article>"},
	}}
	w.pages[duck+"raft"] = serp("Raft", "https://gbk.example/", "https://pdf.example/", "https://large.example/")
	got, err := search(t, w, "raft")
	if err != nil {
		t.Fatal(err)
	}
	if text := got.Results[0].Text; !strings.HasPrefix(text, "你好你好") {
		t.Errorf("GBK: %q", text)
	}
	if text := got.Results[1].Text; text != "" {
		t.Errorf("a PDF: %q", text)
	}
	if text := got.Results[2].Text; !strings.HasPrefix(text, "start x") || strings.Contains(text, "beyond") || utf8.RuneCountInString(text) > MaxText+1 {
		t.Errorf("a large page: %d characters", utf8.RuneCountInString(text))
	}
}

func TestExcerpt(t *testing.T) {
	filler := strings.Repeat("Nothing to see here. ", 60)
	text := "Opening.\n\n" + strings.Repeat(filler+"\n", 6) + "  The raft leader   is elected.\n" + filler + "\nClosing."
	got := excerpt(text, termsOf("raft leader"))
	if !strings.HasPrefix(got, "Opening.\nNothing") || !strings.Contains(got, "…\nThe raft leader is elected.") || utf8.RuneCountInString(got) > MaxText+20 {
		t.Errorf("%d characters: %q … %q", utf8.RuneCountInString(got), got[:40], got[len(got)-60:])
	}
	if got := excerpt("One.\n\nTwo.", nil); got != "One.\nTwo." {
		t.Errorf("a short text: %q", got)
	}
}
