package web

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// The attributes that carry a destination. A scheme the browser will run is a
// click away from being script in this origin, so these are what the sanitizer
// has to have rewritten or removed.
var urlAttrs = map[string]bool{
	"href": true, "src": true, "action": true, "formaction": true,
	"poster": true, "data": true, "xlink:href": true,
}

// The elements that stop being text. bluemonday's UGC policy should remove all of
// them; the test is here so that loosening the policy fails rather than ships.
var unsafeElems = map[string]bool{
	"script": true, "iframe": true, "object": true, "embed": true,
	"form": true, "style": true, "link": true, "meta": true, "base": true,
}

var safeSchemes = map[string]bool{"": true, "http": true, "https": true, "mailto": true}

// FuzzRenderMarkdown drives the boundary where untrusted text becomes HTML:
// goldmark renders it and bluemonday sanitises it, and the result is trusted
// enough to put in a page.
//
// The assertions parse the output instead of searching the string, which is the
// difference that matters: `<script>` as text is a text node and harmless, while
// `&lt;script&gt;` written by hand looks the same to a substring search. Parsing
// asks what the browser will do.
//
// Both document shapes are checked: a body with no place in a tree (an issue or a
// comment), and a README whose relative links are rewritten on the way out.
func FuzzRenderMarkdown(f *testing.F) {
	for _, seed := range []string{
		"plain text",
		"<script>alert(1)</script>",
		"<img src=x onerror=alert(1)>",
		"<IMG SRC=x ONERROR=alert(1)>",
		"[link](javascript:alert(1))",
		"[link](JaVaScRiPt:alert(1))",
		"[link](data:text/html,<script>alert(1)</script>)",
		"<a href=\"jav&#x09;ascript:alert(1)\">x</a>",
		"[link](vbscript:msgbox)",
		"<!-- comment --><script>x</script>",
		"```\n<script>alert(1)</script>\n```\n",
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		"<svg><script>alert(1)</script></svg>",
		"<iframe src=\"https://example.invalid\"></iframe>",
		"<style>body{background:url(javascript:alert(1))}</style>",
		"| a | b |\n|---|---|\n| 1 | 2 |\n",
		"[relative](docs/other.md#heading) and ![img](pic.png)",
		"[climb](../../../../etc/passwd)",
		"[abs](//example.invalid/x)",
		"# heading\n\n- item\n\n> quote\n",
		"",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		w := &Web{}
		for _, doc := range []treeDoc{
			{Repo: "demo"}, // an issue body: no tree
			{Repo: "demo", Ref: "main", Path: "docs/x.md"}, // a README: links rewritten
		} {
			out := string(w.renderTreeMarkdown(doc, src))
			root, err := html.Parse(strings.NewReader(out))
			if err != nil {
				t.Fatalf("rendered HTML does not parse: %v\n%s", err, out)
			}
			checkHTML(t, root, out, src)
		}
	})
}

func checkHTML(t *testing.T, n *html.Node, out, src string) {
	t.Helper()
	if n.Type == html.ElementNode {
		name := strings.ToLower(n.Data)
		if unsafeElems[name] {
			t.Fatalf("%q rendered a <%s> element:\n%s", src, name, out)
		}
		for _, attr := range n.Attr {
			key := strings.ToLower(attr.Key)
			// An event handler is script that runs on an event, whatever the tag.
			if strings.HasPrefix(key, "on") {
				t.Fatalf("%q rendered a %s attribute:\n%s", src, attr.Key, out)
			}
			value := strings.ToLower(strings.TrimSpace(attr.Val))
			switch {
			case urlAttrs[key]:
				// A scheme is the part before the first colon, unless the colon is
				// inside a path or query. Anything not on the list is a scheme a
				// browser may act on.
				if scheme, ok := urlScheme(value); ok && !safeSchemes[scheme] {
					t.Fatalf("%q rendered %s=%q:\n%s", src, attr.Key, attr.Val, out)
				}
			case key == "srcset" || key == "style":
				// These hold more than one value, so the check is for the schemes
				// that matter rather than for a parse.
				for _, bad := range []string{"javascript:", "vbscript:", "expression("} {
					if strings.Contains(value, bad) {
						t.Fatalf("%q rendered %s=%q:\n%s", src, attr.Key, attr.Val, out)
					}
				}
			}
		}
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		checkHTML(t, child, out, src)
	}
}

// urlScheme reports the scheme of a link destination, and whether there is one.
func urlScheme(value string) (string, bool) {
	value = strings.TrimLeft(value, " \t\r\n")
	i := strings.IndexByte(value, ':')
	if i <= 0 {
		return "", false
	}
	scheme := value[:i]
	for _, r := range scheme {
		if !(r == '+' || r == '-' || r == '.' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			// A colon that is not part of a scheme is part of a path, e.g. "a:b.md".
			return "", false
		}
	}
	return scheme, scheme != ""
}
