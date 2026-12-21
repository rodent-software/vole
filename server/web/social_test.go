package web

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanMarkdownParagraphSummarisesAnIntroduction(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		src  string
		want string
	}{
		"heading and emphasis": {
			src:  "# Vole\n\n*The forge that lives in your Git repo.*\n\nMore detail.",
			want: "The forge that lives in your Git repo.",
		},
		"image is skipped": {
			src:  "![collage](assets/header.webp)\n\nA forge for teams.",
			want: "A forge for teams.",
		},
		"links and markup become text": {
			src:  "Read [the guide](https://example.com) for **bold** and `code` &amp; <b>tags</b>.",
			want: "Read the guide for bold and code & tags.",
		},
		"fenced code is skipped": {
			src:  "```\nnot a summary\n```\n\nA short summary.",
			want: "A short summary.",
		},
		"list marker is stripped": {
			src:  "- First item with safe defaults.\n\nSecond paragraph.",
			want: "First item with safe defaults.",
		},
		"empty": {
			src:  "# Only a heading\n\n![image](x.png)\n",
			want: "",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := cleanMarkdownParagraph(tc.src); got != tc.want {
				t.Fatalf("cleanMarkdownParagraph(%q) = %q, want %q", tc.src, got, tc.want)
			}
		})
	}
}

func TestSocialDescriptionTruncatesAtAWordBoundary(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("forge ", 60)
	got := socialDescription(long)
	if !utf8.ValidString(got) {
		t.Fatalf("description is not valid UTF-8: %q", got)
	}
	if n := len([]rune(got)); n > socialDescriptionLimit {
		t.Fatalf("description has %d runes, want at most %d: %q", n, socialDescriptionLimit, got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("description was not shortened with an ellipsis: %q", got)
	}
	if strings.HasSuffix(strings.TrimSuffix(got, "…"), "for") {
		t.Fatalf("description cut through a word: %q", got)
	}
	if got := socialDescription("  short\n description  "); got != "short description" {
		t.Fatalf("short description = %q", got)
	}
}
