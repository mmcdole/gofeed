package xmlfeed

import (
	"testing"

	"github.com/mmcdole/gofeed/v2/internal/feed"
)

func TestResolveHTML(t *testing.T) {
	base := feed.ParseBaseURL("https://example.org/blog/post/")

	if got := ResolveHTML(nil, `<a href="x.html">x</a>`); got != `<a href="x.html">x</a>` {
		t.Errorf("nil base = %q", got)
	}

	// Preserves leading comments and <style>, resolves element-appropriate URI
	// attrs, leaves malformed URIs, non-URL attrs (usemap/data on div/scheme),
	// and empty resource attrs (src="") intact.
	in := `<!-- note --><style>.a{}</style><p>` +
		`<a href="page.html">A</a>` +
		`<img src="pic.jpg" usemap="#nav"/>` +
		`<img src=""/>` +
		`</p><div data="42" scheme="ISBN"></div>` +
		`<object data="movie.swf"></object>` +
		`<video poster="p.jpg" src="http://%zz"></video>` +
		`<form action="submit"><button formaction="alt">Go</button></form>`
	got := ResolveHTML(base, in)
	want := `<!-- note --><style>.a{}</style><p>` +
		`<a href="https://example.org/blog/post/page.html">A</a>` +
		`<img src="https://example.org/blog/post/pic.jpg" usemap="#nav"/>` +
		`<img src=""/>` +
		`</p><div data="42" scheme="ISBN"></div>` +
		`<object data="https://example.org/blog/post/movie.swf"></object>` +
		`<video poster="https://example.org/blog/post/p.jpg" src="http://%zz"></video>` +
		`<form action="https://example.org/blog/post/submit"><button formaction="https://example.org/blog/post/alt">Go</button></form>`
	if got != want {
		t.Errorf("ResolveHTML:\ngot:  %s\nwant: %s", got, want)
	}

	if v := ResolveHTMLAttr(base, "a", "href", "x"); v != "https://example.org/blog/post/x" {
		t.Errorf("ResolveHTMLAttr a/@href = %q", v)
	}
	if v := ResolveHTMLAttr(base, "img", "usemap", "#nav"); v != "#nav" {
		t.Errorf("ResolveHTMLAttr img/@usemap = %q, want #nav", v)
	}
	if v := ResolveHTMLAttr(base, "div", "data", "42"); v != "42" {
		t.Errorf("ResolveHTMLAttr div/@data = %q, want 42", v)
	}
	if v := ResolveHTMLAttr(base, "img", "src", ""); v != "" {
		t.Errorf("ResolveHTMLAttr img/@src empty = %q, want empty", v)
	}
}
