package websearch

import (
	"encoding/base64"
	"net/url"
	"reflect"
	"testing"
)

// TestEngines: each engine's result page is read as the engine writes it,
// without its ads, and its redirects are followed on paper.
func TestEngines(t *testing.T) {
	const coded = "https://node.example/en?a=b&c=d"
	for name, c := range map[string]struct {
		page string
		want []Result
		// targets are where the results lead, empty for none.
		targets []string
	}{
		"DuckDuckGo": {`<div id="links" class="results">
<div class="result results_links result--ad"><h2><a class="result__a" href="https://duckduckgo.com/y.js?ad_domain=x">Sponsored</a></h2></div>
<div class="result results_links web-result"><h2 class="result__title"><a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fnode.example%2Fen%3Fa%3Db%26c%3Dd&amp;rut=abc">About <b>Node</b></a></h2>
<a class="result__snippet" href="#">Node is a
  runtime.</a></div>
<div class="result"><a class="result__a" href="https://plain.example/">Plain</a></div>
<div class="result"><a class="result__a" href="//duckduckgo.com/y.js?x=1">Ad</a></div></div>`,
			[]Result{
				{Title: "About Node", URL: "//duckduckgo.com/l/?uddg=https%3A%2F%2Fnode.example%2Fen%3Fa%3Db%26c%3Dd&rut=abc", Snippet: "Node is a runtime."},
				{Title: "Plain", URL: "https://plain.example/"},
				{Title: "Ad", URL: "//duckduckgo.com/y.js?x=1"},
			}, []string{coded, "https://plain.example/", ""}},
		"360": {`<ul class="result"><li class="res-list"><h3 class="res-title"><a href="https://www.so.com/link?m=1" data-mdurl="https://node.example/en?a=b&amp;c=d">关于 <em>Node</em></a></h3><p class="res-desc">一个运行时。</p></li>
<li class="res-list"><h3 class="g-title"><a href="#">360 百科</a></h3></li>
<li class="res-list"><h3 class="res-title"><a href="https://www.so.com/link?m=2">没有网址</a></h3><div data-result-summary="1">摘要</div></li></ul>`,
			[]Result{{Title: "关于 Node", URL: coded, Snippet: "一个运行时。"}, {Title: "没有网址", Snippet: "摘要"}},
			[]string{coded, ""}},
		"Bing": {`<ol id="b_results"><li class="b_algo"><h2><a href="https://www.bing.com/ck/a?!&amp;&amp;p=abc&amp;u=a1` + base64.RawURLEncoding.EncodeToString([]byte(coded)) + `&amp;ntb=1">Node</a></h2><div class="b_caption"><p>A runtime.</p></div></li>
<li class="b_ad"><h2><a href="https://ad.example">Ad</a></h2></li><li class="b_algo"><h2><a href="https://www.bing.com/maps">Maps</a></h2></li></ol>`,
			[]Result{{Title: "Node", URL: "https://www.bing.com/ck/a?!&&p=abc&u=a1" + base64.RawURLEncoding.EncodeToString([]byte(coded)) + "&ntb=1", Snippet: "A runtime."}, {Title: "Maps", URL: "https://www.bing.com/maps"}},
			[]string{coded, ""}},
	} {
		for _, e := range engines {
			if e.name != name {
				continue
			}
			got := e.results(parse(t, c.page))
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: %+v", name, got)
				continue
			}
			base, err := url.Parse(e.address)
			if err != nil {
				t.Fatal(err)
			}
			for i, want := range c.targets {
				u, err := base.Parse(got[i].URL)
				if err != nil {
					t.Fatal(err)
				}
				to := ""
				if u = e.target(u); u != nil && isPublic(u) {
					to = u.String()
				}
				if to != want {
					t.Errorf("%s: result %d leads to %q, want %q", name, i, to, want)
				}
			}
		}
	}
}
