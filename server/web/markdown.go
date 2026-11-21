package web

// The markdown boundary. Issue bodies, comments, release notes and a repository
// README are authored by pushes, so this is where untrusted text becomes HTML
// that is safe to place in a page: goldmark renders it, bluemonday sanitises it,
// and only the result is marked template.HTML.

import (
	"bytes"
	"html/template"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"

	"rodent.software/vole/forge/instancerepo"
	"rodent.software/vole/metadata"
)

var (
	markdown  = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Typographer))
	sanitizer = bluemonday.UGCPolicy()
	// xrefRE matches the two ways a body names another entity: the durable ULID and
	// the short alias. The alias is deliberately only digits, so it can never be
	// confused with a ULID prefix, and a number longer than nine digits is not a
	// plausible issue number while a 26-character ULID that happens to be all digits
	// is still too long to match here.
	xrefRE = regexp.MustCompile(`#([0-9A-HJKMNP-TV-Z]{26})\b|#([0-9]{1,9})\b`)
)

// treeDoc is a document that lives at a path in a repository, which is what a
// relative link inside it resolves against. An empty Ref means the content is not
// a file in a tree — an issue body, a comment, release notes — and relative links
// in it are left exactly as they were written.
type treeDoc struct {
	Repo string
	Ref  string
	Path string
	// Instance marks the introduction written in the instance repository. It
	// has no Ref to resolve against, and the only files it can name are the
	// customization assets under assets/, which are served from a fixed URL.
	Instance bool
	// Mentions links @name to the account it addresses. It is set for the
	// documents that address people — an issue, a comment, a change request, a
	// release note — and left off for a README or a documentation file, where a
	// name is an example rather than somebody being spoken to. The same bodies
	// are the ones CI evaluates mentions in.
	Mentions bool
}

// renderMarkdown converts untrusted commit content into HTML that is safe to put
// in a page. Issues are authored by pushes, so this is the boundary where a
// <script> tag stops being text.
//
// `#<ulid>` becomes a link to the issue. That is done on the markdown source
// rather than on the HTML, and fenced code blocks are skipped so a reference
// inside a code sample stays literal. `@name` becomes a link to the account's
// profile on the same terms: the mention scanner CI uses decides what counts, so
// the page and a workflow agree about who was addressed.
func (w *Web) renderMarkdown(repoName, src string) template.HTML {
	return w.renderTreeMarkdown(treeDoc{Repo: repoName, Mentions: true}, src)
}

// renderInstanceMarkdown renders the landing page's introduction. An instance
// admin writes it on the home page rather than pushing it, but it is still text
// from a form that ends up in a page, so it goes through the same parser and
// sanitizer as an issue body. It has no repository and addresses nobody: `#123` stays literal
// and `@name` stays a name.
//
// A relative link in it is a path in the instance repository, and the only
// files that repository serves are the assets, so `![logo](assets/logo.png)`
// finds the picture instead of resolving against the landing page's URL.
func (w *Web) renderInstanceMarkdown(src string) template.HTML {
	return w.renderTreeMarkdown(treeDoc{Instance: true}, src)
}

// renderTreeMarkdown is renderMarkdown for a document that has a place in the
// tree. A README is rendered from the repository overview and from the code
// browser, so a link written as `docs/getting-started.md` would resolve under
// `/<repo>` and 404; here it is resolved against the document's own directory
// and pointed at the code browser, which is the surface that serves files.
func (w *Web) renderTreeMarkdown(doc treeDoc, src string) template.HTML {
	// #123 names an issue in a repository. An instance-level document has no
	// repository, so the reference is left as text rather than turned into a
	// link with an empty repository in it.
	if doc.Repo != "" {
		src = linkCrossReferences(doc.Repo, src)
	}
	source := []byte(src)
	parsed := markdown.Parser().Parse(text.NewReader(source))
	rewriteTreeLinks(parsed, doc)
	if doc.Mentions {
		w.linkMentions(parsed, source)
	}
	var buf bytes.Buffer
	if err := markdown.Renderer().Render(&buf, source, parsed); err != nil {
		return template.HTML(template.HTMLEscapeString(src))
	}
	return template.HTML(sanitizer.SanitizeBytes(buf.Bytes()))
}

// rewriteTreeLinks points the relative links and images in a tree document at the
// file they name. It works on the parsed tree rather than on the markdown text so
// that every destination goldmark understands is covered the same way, including
// reference-style links and images.
func rewriteTreeLinks(doc ast.Node, tree treeDoc) {
	ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.Link:
			if href, ok := docHref(tree, string(v.Destination), false); ok {
				v.Destination = []byte(href)
			}
		case *ast.Image:
			if href, ok := docHref(tree, string(v.Destination), true); ok {
				v.Destination = []byte(href)
			}
		}
		return ast.WalkContinue, nil
	})
}

// docHref resolves one destination written in a tree document into the URL that
// serves it, reporting false for a destination that is already somewhere else:
// a scheme, a protocol-relative `//host`, a site-absolute `/path`, a bare
// `#anchor`/`?query` that refers to the document itself, or any document that
// does not live in a tree at all.
//
// A fragment and query on a relative link are kept, so `docs/x.md#heading`
// previews the file and then jumps. `..` is clamped at the repository root rather
// than allowed to walk out of it.
func docHref(doc treeDoc, dest string, image bool) (string, bool) {
	if doc.Instance {
		return instanceAssetHref(dest)
	}
	if doc.Ref == "" || dest == "" || strings.HasPrefix(dest, "/") {
		return "", false
	}
	u, err := url.Parse(dest)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "", false
	}
	name, suffix := dest, ""
	if i := strings.IndexAny(dest, "?#"); i >= 0 {
		name, suffix = dest[:i], dest[i:]
	}
	if name == "" {
		return "", false
	}
	dir := path.Dir(doc.Path)
	if dir == "." {
		dir = ""
	}
	// A trailing slash, or a reference to a directory itself, opens the tree.
	directory := strings.HasSuffix(name, "/") || name == "." || name == ".."
	target := path.Join(dir, name)
	if target == "." {
		target = ""
	}
	for strings.HasPrefix(target, "../") {
		target = strings.TrimPrefix(target, "../")
	}
	if target == ".." {
		target = ""
	}

	base := "/" + url.PathEscape(doc.Repo) + "/"
	ref := url.PathEscape(doc.Ref)
	switch {
	case image:
		return base + "raw/" + ref + "/" + target + suffix, true
	case directory && target == "":
		// The repository root, which the code page is: there is no tree route
		// for an empty path.
		return base + "code?ref=" + url.QueryEscape(doc.Ref), true
	case directory:
		return base + "tree/" + ref + "/" + target + suffix, true
	case isMarkdown(target):
		// A documentation link wants the rendered page, and it opens on the same
		// surface with a toggle back to the source.
		return base + "blob/" + ref + "/" + target + "?preview=1" + suffix, true
	default:
		return base + "blob/" + ref + "/" + target + suffix, true
	}
}

// instanceAssetHref points a relative destination in the instance introduction
// at the customization asset it names. CSS, images and fonts under assets/ are
// the only files the instance repository serves, so anything else is left as
// written rather than linked to a route that does not exist. A fragment and
// query are kept, and `..` is clamped at the repository root.
func instanceAssetHref(dest string) (string, bool) {
	if dest == "" || strings.HasPrefix(dest, "/") {
		return "", false
	}
	u, err := url.Parse(dest)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "", false
	}
	name, suffix := dest, ""
	if i := strings.IndexAny(dest, "?#"); i >= 0 {
		name, suffix = dest[:i], dest[i:]
	}
	if name == "" {
		return "", false
	}
	target := strings.TrimPrefix(path.Clean("/"+name), "/")
	if !strings.HasPrefix(target, instancerepo.AssetsPrefix) {
		return "", false
	}
	rel := strings.TrimPrefix(target, instancerepo.AssetsPrefix)
	if rel == "" {
		return "", false
	}
	return instanceAssetPrefix + instancerepo.AssetsPrefix + pathURL(rel) + suffix, true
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
			groups := xrefRE.FindStringSubmatch(m)
			if groups[1] != "" {
				return "[#" + groups[1] + "](/" + repoName + "/issues/" + groups[1] + ")"
			}
			// A number is kind-agnostic: it may name an issue or a change request, and
			// only the server can say which. One route answers both.
			return "[#" + groups[2] + "](/" + repoName + "/n/" + groups[2] + ")"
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

// linkMentions turns `@name` into a link to the account's profile. It works on
// the parsed tree rather than on the source text so that everything goldmark
// already understands stays correct: a mention inside inline code, a fenced
// block, an image, or another link's label is left exactly as written, and a
// backslash escape is still visible in the raw segment and therefore still
// literal.
//
// Only names that belong to an account become links. A typo, or a name that
// addresses nobody, stays text: a profile link that 404s is worse than a mention
// that does not open anything.
func (w *Web) linkMentions(doc ast.Node, source []byte) {
	var nodes []*ast.Text
	ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		t, ok := n.(*ast.Text)
		if !ok || t.IsRaw() || !mentionProse(n) {
			return ast.WalkContinue, nil
		}
		nodes = append(nodes, t)
		return ast.WalkContinue, nil
	})
	for _, node := range nodes {
		w.linkMentionNode(node, source)
	}
}

// mentionProse reports whether a text node is prose a mention may be linked in:
// not the inside of code, a link, an autolink, or an image.
func mentionProse(n ast.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.(type) {
		case *ast.Link, *ast.AutoLink, *ast.Image, *ast.CodeSpan, *ast.CodeBlock, *ast.FencedCodeBlock:
			return false
		}
	}
	return true
}

// linkMentionNode rewrites one text node into prose and links. The spans come from
// metadata.EachMention, which is the scanner the trigger server evaluates, so
// what the page links and what wakes a workflow cannot drift apart.
func (w *Web) linkMentionNode(node *ast.Text, source []byte) {
	raw := node.Segment.Value(source)
	type mention struct {
		start, end int // byte offsets into raw, the '@' included
		href       string
	}
	var found []mention
	metadata.EachMention(string(raw), func(start, end int, name string) bool {
		ref := w.userRef(name)
		if !ref.Known {
			return true
		}
		found = append(found, mention{start: start, end: end, href: ref.Href})
		return true
	})
	if len(found) == 0 {
		return
	}

	base := node.Segment.Start
	var replacement []ast.Node
	last := node.Segment.Start
	for _, m := range found {
		start, end := base+m.start, base+m.end
		if start > last {
			replacement = append(replacement, ast.NewTextSegment(text.NewSegment(last, start)))
		}
		link := ast.NewLink()
		link.Destination = []byte(m.href)
		link.AppendChild(link, ast.NewTextSegment(text.NewSegment(start, end)))
		replacement = append(replacement, link)
		last = end
	}
	if last < node.Segment.Stop {
		replacement = append(replacement, ast.NewTextSegment(text.NewSegment(last, node.Segment.Stop)))
	}
	if len(replacement) == 0 {
		return
	}

	parent := node.Parent()
	parent.ReplaceChild(parent, node, replacement[0])
	cursor := replacement[0]
	for _, n := range replacement[1:] {
		parent.InsertAfter(parent, cursor, n)
		cursor = n
	}
}
