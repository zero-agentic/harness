package websearch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	readability "codeberg.org/readeck/go-readability/v2"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	maxRedirects = 5
	maxPageBytes = 2 << 20
)

// userAgent is a plain browser's: the engines refuse what names itself a
// program.
const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"

var (
	errNotPublic = errors.New("the address is not on the public web")
	errNotPage   = errors.New("it is not a web page")
)

// page is a web page, and where it was in the end.
type page struct {
	url *url.URL
	doc *html.Node
}

// get is the web page at address, asked for in the language of query.
func (c *Client) get(ctx context.Context, address, query string) (page, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return page{}, err
	}
	if !isPublic(r.URL) {
		return page{}, errNotPublic
	}
	r.Header.Set("User-Agent", userAgent)
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	r.Header.Set("Accept-Language", "en-US,en;q=0.9")
	if strings.ContainsFunc(query, isHan) {
		r.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	}
	res, err := c.web.Do(r)
	if e, ok := errors.AsType[*url.Error](err); ok {
		// The address, which holds the query, is known.
		err = e.Err
	}
	if err != nil {
		return page{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return page{}, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	contentType := res.Header.Get("Content-Type")
	if kind, _, _ := mime.ParseMediaType(contentType); !slices.Contains([]string{"text/html", "application/xhtml+xml"}, kind) {
		return page{}, errNotPage
	}
	body, err := charset.NewReader(io.LimitReader(res.Body, maxPageBytes), contentType)
	if err != nil {
		return page{}, err
	}
	doc, err := html.Parse(body)
	if err != nil {
		return page{}, err
	}
	return page{url: res.Request.URL, doc: doc}, nil
}

// article is the text of the article at address, as far as MaxText goes.
func (c *Client) article(ctx context.Context, address, query string) (text string, err error) {
	// A page made to break the parser costs its text, not the app.
	defer func() {
		if recover() != nil {
			text, err = "", errNotPage
		}
	}()
	p, err := c.get(ctx, address, query)
	if err != nil {
		return "", err
	}
	a, err := readability.FromDocument(p.doc, p.url)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := a.RenderText(&b); err != nil {
		return "", err
	}
	return excerpt(b.String(), termsOf(query)), nil
}

// excerpt is text within MaxText characters: of a longer one, the paragraphs
// that share the most terms, in their order, and the first ones as far as
// there is room.
func excerpt(text string, terms []string) string {
	type paragraph struct {
		text          string
		index, shared int
	}
	var all []paragraph
	for line := range strings.Lines(text) {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			all = append(all, paragraph{line, len(all), shared(terms, line)})
		}
	}
	slices.SortStableFunc(all, func(a, b paragraph) int { return b.shared - a.shared })
	room, kept := MaxText, 0
	for i := range all {
		n := utf8.RuneCountInString(all[i].text)
		if n > room {
			all[i].text = string([]rune(all[i].text)[:room]) + "…"
			n = room
		}
		kept++
		if room -= n + 1; room <= 0 {
			break
		}
	}
	all = all[:kept]
	slices.SortFunc(all, func(a, b paragraph) int { return a.index - b.index })
	var out []string
	last := -1
	for _, p := range all {
		if p.index > last+1 {
			out = append(out, "…")
		}
		out = append(out, p.text)
		last = p.index
	}
	return strings.Join(out, "\n")
}

// isPublic reports whether u is a page of the public web, as far as its name
// tells: not an address or a name of a private network, and without a sign-in.
func isPublic(u *url.URL) bool {
	if u.Scheme != "http" && u.Scheme != "https" || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedSpace.Contains(ip)
	}
	top := host[strings.LastIndex(host, ".")+1:]
	// A last part of digits is an address in an old form, such as 127.1.
	return top != host && strings.Trim(top, "0123456789") != "" && !strings.HasPrefix(top, "0x") && !slices.Contains(privateNames, top)
}

// sharedSpace are the addresses carriers use between them and their customers.
var sharedSpace = netip.MustParsePrefix("100.64.0.0/10")

// privateNames are the top-level names of private networks.
var privateNames = []string{"local", "localhost", "internal", "lan", "home", "corp", "arpa", "test", "invalid", "onion"}
