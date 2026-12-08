package web

import "testing"

func TestGetDomain(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.wired.com/feed/rss":       "wired.com",
		"https://wired.com/story/x":            "wired.com",
		"https://www.jwz.org/blog/":            "jwz.org",
		"https://wwwexample.com/":              "wwwexample.com",
		"https://www.www.example.com/":         "www.example.com",
		"example.com/path":                     "example.com",
		"https://news.ycombinator.com/item?id": "news.ycombinator.com",
	} {
		got, err := getDomain(in)
		if err != nil || got != want {
			t.Errorf("getDomain(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestLinkify(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{
			"Wired story https://www.wired.com/story/x/",
			`Wired story <a href="https://www.wired.com/story/x/">wired.com</a>`,
		},
		{
			"see example.com/a for more",
			`see <a href="https://example.com/a">example.com</a> for more`,
		},
		{
			// Text around links is escaped, so feed or page titles can't inject HTML.
			`<script>alert(1)</script> & "x" https://e.com/?a=1&b=2`,
			`&lt;script&gt;alert(1)&lt;/script&gt; &amp; &#34;x&#34; <a href="https://e.com/?a=1&amp;b=2">e.com</a>`,
		},
		{
			`https://e.com/"onmouseover="alert(1)`,
			// The URL ends at the quote; the rest is escaped text, not an attribute.
			`<a href="https://e.com/">e.com</a>&#34;onmouseover=&#34;alert(1)`,
		},
		{
			"mail me@example.com",
			"mail me@example.com",
		},
		{
			"no links here",
			"no links here",
		},
	} {
		if got := linkify(tc.in); got != tc.want {
			t.Errorf("linkify(%q)\n got %s\nwant %s", tc.in, got, tc.want)
		}
	}
}
