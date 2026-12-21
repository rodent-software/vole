package web

// Link-preview metadata. A forge is often shared as a URL in chat or mail, so
// every full page carries a description, canonical URL, and Open Graph/Twitter
// tags. The values are kept plain and short here; the template only prints them
// into attribute values, where html/template escapes them.

import (
	"net/http"
	"strings"
	"unicode"
)

const (
	// socialCardPath is the built-in preview image shared by every page.
	socialCardPath = "/-/static/social-card.png"
	// socialDescriptionLimit keeps previews readable in one line.
	socialDescriptionLimit = 200
	// defaultSocialDescription is the fallback for pages without their own.
	defaultSocialDescription = "A self-hosted Git forge for code, issues, change requests, CI, releases, and sites."
)

// pageURL is the absolute URL of the current page without its query string. A
// query names a filter or a page of results rather than a different document,
// so the canonical URL stays stable while the reader searches or pages.
func (w *Web) pageURL(r *http.Request) string {
	p := r.URL.EscapedPath()
	if p == "" {
		p = "/"
	}
	return w.canonicalBase(r) + p
}

// socialTitle is the title for link previews. The landing page names only the
// instance; every other page leads with its own title and then names the site.
func socialTitle(r *http.Request, title, instanceName string) string {
	if r.URL.Path == "/" || title == "" {
		return instanceName
	}
	return title + " · " + instanceName
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// socialDescription trims a plain-text description and shortens it at a word
// boundary so a long repository description cannot dominate a preview.
func socialDescription(s string) string {
	s = collapseSpace(s)
	runes := []rune(s)
	if len(runes) <= socialDescriptionLimit {
		return s
	}
	cut := socialDescriptionLimit - 1
	for i := cut; i > socialDescriptionLimit/2; i-- {
		if unicode.IsSpace(runes[i]) {
			cut = i
			break
		}
	}
	return strings.TrimSpace(string(runes[:cut])) + "…"
}
