package web

// Link-preview metadata. A forge is often shared as a URL in chat or mail, so
// every full page carries a description, canonical URL, and Open Graph/Twitter
// tags. The values are kept plain and short here; the template only prints them
// into attribute values, where html/template escapes them.

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"unicode"
)

const (
	// socialCardPath is the built-in preview image shared by every page.
	socialCardPath = "/-/static/social-card.png"
	// socialDescriptionLimit keeps previews readable in one line.
	socialDescriptionLimit = 200
	// defaultSocialDescription is used before an instance introduction exists.
	defaultSocialDescription = "A self-hosted Git forge for code, issues, change requests, CI, releases, and sites."
)

var (
	socialImageRE    = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	socialLinkRE     = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	socialRefLinkRE  = regexp.MustCompile(`!?\[([^\]]*)\]\[[^\]]*\]`)
	socialHTMLTagRE  = regexp.MustCompile(`<[^>]*>`)
	socialEmphasisRE = strings.NewReplacer("**", "", "__", "", "~~", "", "*", "", "_", "", "`", "")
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

// cleanMarkdownParagraph extracts the first text paragraph from a Markdown
// document for a description. Headings are skipped so a README's title does not
// become its summary, images are dropped, links keep their text, and fenced
// code is ignored. The result is plain text and safe to place in an attribute.
func cleanMarkdownParagraph(src string) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var out strings.Builder
	inFence := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			if out.Len() > 0 {
				break
			}
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if line == "" {
			if out.Len() > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			if out.Len() > 0 {
				break
			}
			continue
		}
		for {
			if strings.HasPrefix(line, "> ") {
				line = strings.TrimSpace(line[2:])
				continue
			}
			if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "+ ") {
				line = strings.TrimSpace(line[2:])
				continue
			}
			break
		}
		line = cleanMarkdownInline(line)
		if line == "" {
			continue
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(line)
	}
	return collapseSpace(out.String())
}

func cleanMarkdownInline(s string) string {
	s = socialImageRE.ReplaceAllString(s, "")
	s = socialLinkRE.ReplaceAllString(s, "$1")
	s = socialRefLinkRE.ReplaceAllString(s, "$1")
	s = socialHTMLTagRE.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = socialEmphasisRE.Replace(s)
	return collapseSpace(s)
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
