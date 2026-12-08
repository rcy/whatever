package web

import (
	"fmt"
	"html"
	"net/url"
	"strings"

	g "maragu.dev/gomponents"
	"mvdan.cc/xurls/v2"
)

// linkify returns text as HTML with its URLs turned into links showing the
// domain. Note text can come from outside sources (feed titles, fetched page
// titles, webhooks), so everything is HTML-escaped and only http(s) URLs
// become links.
func linkify(text string) string {
	re := xurls.Relaxed()
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringIndex(text, -1) {
		b.WriteString(html.EscapeString(text[last:m[0]]))
		b.WriteString(linkHTML(text[m[0]:m[1]]))
		last = m[1]
	}
	b.WriteString(html.EscapeString(text[last:]))
	return b.String()
}

// linkHTML renders a single xurls match. Emails and anything that isn't an
// http(s) URL are returned as escaped text.
func linkHTML(match string) string {
	if strings.Contains(match, "@") && !strings.Contains(match, "/") {
		return html.EscapeString(match)
	}
	u, err := url.Parse(match)
	if err != nil {
		return html.EscapeString(match)
	}
	if u.Scheme == "" {
		// Relaxed matches like "example.com/x" have no scheme; reparse so the
		// host is recognized.
		u, err = url.Parse("https://" + match)
		if err != nil {
			return html.EscapeString(match)
		}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return html.EscapeString(match)
	}
	domain, err := getDomain(u.String())
	if err != nil || domain == "" {
		domain = match
	}
	return fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(u.String()), html.EscapeString(domain))
}

// Return all the links in a string
func getLinks(text string) []string {
	re := xurls.Relaxed()
	return re.FindAllString(text, -1)
}

// return the domain from the url with leading www removed
func getDomain(link string) (string, error) {
	if !strings.HasPrefix(link, "http") {
		link = "https://" + link
	}
	url, err := url.Parse(link)
	if err != nil {
		return "", err
	}

	host := strings.TrimPrefix(url.Host, "www.")

	return host, nil
}

func linkifyNode(text string) g.Node {
	return g.Raw(linkify(text))
}
