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

	if v := resolveHTMLAttr(base, "a", "href", "x"); v != "https://example.org/blog/post/x" {
		t.Errorf("resolveHTMLAttr a/@href = %q", v)
	}
	if v := resolveHTMLAttr(base, "img", "usemap", "#nav"); v != "#nav" {
		t.Errorf("resolveHTMLAttr img/@usemap = %q, want #nav", v)
	}
	if v := resolveHTMLAttr(base, "div", "data", "42"); v != "42" {
		t.Errorf("resolveHTMLAttr div/@data = %q, want 42", v)
	}
	if v := resolveHTMLAttr(base, "img", "src", ""); v != "" {
		t.Errorf("resolveHTMLAttr img/@src empty = %q, want empty", v)
	}
}

func TestResolveHTMLAttrSrcset(t *testing.T) {
	base := feed.ParseBaseURL("https://example.org/blog/post/")

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"one URL", "a.png", "https://example.org/blog/post/a.png"},
		{"density descriptors", "a.png 1x, /a-2x.png 2x", "https://example.org/blog/post/a.png 1x, https://example.org/a-2x.png 2x"},
		{"width descriptors on lines", "\n  a.png 480w,\n  b.png 800w\n", "\n  https://example.org/blog/post/a.png 480w,\n  https://example.org/blog/post/b.png 800w\n"},
		{"no descriptors", "a.png, b.png 2x", "https://example.org/blog/post/a.png, https://example.org/blog/post/b.png 2x"},
		{"no space after comma", "a.png 1x,b.png 2x", "https://example.org/blog/post/a.png 1x,https://example.org/blog/post/b.png 2x"},
		{"commas in URL", "/img/w_400,c_fit/a.png 1x, /img/w_800,c_fit/a.png 2x", "https://example.org/img/w_400,c_fit/a.png 1x, https://example.org/img/w_800,c_fit/a.png 2x"},
		{"comma in parentheses", "a.png foo(1, 2), b.png 2x", "https://example.org/blog/post/a.png foo(1, 2), https://example.org/blog/post/b.png 2x"},
		{"protocol-relative URL", "//cdn.example.org/a.png 2x", "https://cdn.example.org/a.png 2x"},
		{"absolute and data URLs", "https://cdn.example.org/a.png 1x, data:image/gif;base64,R0lGODlhAQABAAAAACw= 2x", "https://cdn.example.org/a.png 1x, data:image/gif;base64,R0lGODlhAQABAAAAACw= 2x"},
		{"malformed URL", "http://%zz 1x, b.png 2x", "http://%zz 1x, https://example.org/blog/post/b.png 2x"},
		{"empty", "", ""},
		{"separators only", " , ", " , "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, tag := range []string{"img", "source"} {
				if got := resolveHTMLAttr(base, tag, "srcset", tt.in); got != tt.want {
					t.Errorf("resolveHTMLAttr %s/@srcset = %q, want %q", tag, got, tt.want)
				}
			}
		})
	}

	if v := resolveHTMLAttr(base, "div", "srcset", "a.png 1x"); v != "a.png 1x" {
		t.Errorf("resolveHTMLAttr div/@srcset = %q, want it unchanged", v)
	}
}
