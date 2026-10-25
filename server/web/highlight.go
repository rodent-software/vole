package web

// Server-side syntax highlighting for source blobs. Chroma is a library, not a
// browser asset: the page ships coloured HTML and no highlighting script, which
// keeps code browsing fast and works with JavaScript disabled.

import (
	"bytes"
	"html/template"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

// highlightCode returns coloured HTML for a source file, or "" when no lexer
// recognises it. The caller falls back to a plain, line-numbered view, which is
// the honest result for a file we cannot classify.
func highlightCode(path, src string) template.HTML {
	lexer := lexers.Match(path)
	if lexer == nil {
		lexer = lexers.Analyse(src)
	}
	if lexer == nil {
		return ""
	}
	lexer = chroma.Coalesce(lexer)
	it, err := lexer.Tokenise(nil, src)
	if err != nil {
		return ""
	}
	var buf bytes.Buffer
	// Classes rather than inline styles: the palette lives in vole.css beside the
	// rest of the theme and changes with it.
	f := html.New(html.WithClasses(true), html.WithLineNumbers(true))
	if err := f.Format(&buf, styles.Get("github-dark"), it); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
