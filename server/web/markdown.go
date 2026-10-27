package web

// The markdown boundary. Issue bodies, comments, release notes and a repository
// README are authored by pushes, so this is where untrusted text becomes HTML
// that is safe to place in a page: goldmark renders it, bluemonday sanitises it,
// and only the result is marked template.HTML.

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

var (
	markdown  = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Typographer))
	sanitizer = bluemonday.UGCPolicy()
	xrefRE    = regexp.MustCompile(`#([0-9A-HJKMNP-TV-Z]{26})\b`)
)

// renderMarkdown converts untrusted commit content into HTML that is safe to put
// in a page. Issues are authored by pushes, so this is the boundary where a
// <script> tag stops being text.
//
// `#<ulid>` becomes a link to the issue. That is done on the markdown source
// rather than on the HTML, and fenced code blocks are skipped so a reference
// inside a code sample stays literal.
func (w *Web) renderMarkdown(repoName, src string) template.HTML {
	src = linkCrossReferences(repoName, src)
	var buf bytes.Buffer
	if err := markdown.Convert([]byte(src), &buf); err != nil {
		return template.HTML(template.HTMLEscapeString(src))
	}
	return template.HTML(sanitizer.SanitizeBytes(buf.Bytes()))
}

func linkCrossReferences(repoName, src string) string {
	var out strings.Builder
	inFence := false
	for _, line := range strings.SplitAfter(src, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			out.WriteString(line)
			continue
		}
		if inFence {
			out.WriteString(line)
			continue
		}
		out.WriteString(xrefRE.ReplaceAllStringFunc(line, func(m string) string {
			id := strings.TrimPrefix(m, "#")
			return "[#" + id + "](/r/" + repoName + "/issues/" + id + ")"
		}))
	}
	return out.String()
}

// isMarkdown names the extensions the web renders instead of showing as source.
func isMarkdown(path string) bool {
	switch strings.ToLower(path[strings.LastIndexByte(path, '.')+1:]) {
	case "md", "markdown", "mdown", "mkd":
		return true
	}
	return false
}
