package web

// A mention on the page has to mean what a mention means to CI. The scanner is
// metadata.EachMention, the one the trigger server uses, and the renderer only
// links names that belong to an account. These tests hold both halves: what is
// linked, and what deliberately is not.

import (
	"strings"
	"testing"
)

func TestMentionsBecomeProfileLinks(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	html := string(s.web.renderMarkdown("demo", "hi @alice, take a look"))

	if !strings.Contains(html, `href="/-/u/alice"`) || !strings.Contains(html, ">@alice</a>") {
		t.Fatalf("mention was not linked:\n%s", html)
	}
}

func TestMentionLinksSkipWhatIsNotAnAddress(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	cases := []struct {
		name string
		src  string
	}{
		{"email", "mail alice@example.com about it"},
		{"url", "see https://example.test/@alice"},
		{"inline code", "use `@alice` in a sample"},
		{"fenced block", "```\n@alice\n```"},
		{"escaped", `write \@alice literally`},
		{"unknown name", "hi @nobody"},
		{"path", "look in docs/@alice/readme"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			html := string(s.web.renderMarkdown("demo", c.src))
			if strings.Contains(html, "/-/u/alice") || strings.Contains(html, "/-/u/nobody") {
				t.Fatalf("%s was linked:\n%s", c.name, html)
			}
		})
	}
}

// A mention inside an existing link's label must not become a nested link: the
// browser would close the outer one and the markdown the author wrote would no
// longer say what the page shows.
func TestMentionInsideALinkIsLeftAlone(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	html := string(s.web.renderMarkdown("demo", "[ask @alice](https://example.test/ask)"))

	if got := strings.Count(html, "<a "); got != 1 {
		t.Fatalf("link count = %d, want 1:\n%s", got, html)
	}
	if !strings.Contains(html, `href="https://example.test/ask"`) {
		t.Fatalf("the author's link was rewritten:\n%s", html)
	}
}

// A README is documentation, not somebody being addressed, so it is rendered
// without profile links even though the same account exists.
func TestDocumentationDoesNotLinkMentions(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	html := string(s.web.renderTreeMarkdown(treeDoc{Repo: "demo"}, "the @alice flag turns it on"))

	if strings.Contains(html, "/-/u/alice") {
		t.Fatalf("a README mention became a profile link:\n%s", html)
	}
}

// Mentions at the edge of prose still count: after a line break and after
// punctuation, which is how people actually write them.
func TestMentionAtLineStartAndAfterPunctuation(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for _, src := range []string{
		"first line\n@alice please look",
		"(@alice) please look",
	} {
		html := string(s.web.renderMarkdown("demo", src))
		if !strings.Contains(html, `href="/-/u/alice"`) {
			t.Fatalf("%q was not linked:\n%s", src, html)
		}
	}
}

// The link survives sanitisation: if bluemonday dropped it, the page would show
// plain text and the test above would still pass on the raw markdown.
func TestMentionLinkSurvivesTheSanitizer(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	html := string(s.web.renderMarkdown("demo", "@alice"))
	if !strings.Contains(html, `href="/-/u/alice"`) {
		t.Fatalf("the sanitised mention is not a link:\n%s", html)
	}
}
