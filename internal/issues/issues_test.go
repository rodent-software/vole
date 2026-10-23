package issues

import (
	"strings"
	"testing"
	"time"
)

const (
	idA = "01M5JR2JK29KKMAA1T9MDNTPBP"
	idB = "01M5JR2JK29KKMAA1T9MDNTPBQ"
	idC = "01M5JR2JK29KKMAA1T9MDNTPBR"
)

func validContents() map[string]string {
	return map[string]string{
		"issues/" + idA + "/issue.md": "---\n" +
			`title: "It broke"` + "\n" +
			"state: open\n" +
			"author: keenan\n" +
			"created: 2026-10-22T21:00:00Z\n" +
			"labels:\n" +
			"  - bug\n" +
			"  - needs-repro\n" +
			"---\n" +
			"Steps to reproduce.\n",
		"issues/" + idA + "/comments/" + idB + ".md": "---\nauthor: alice\ncreated: 2026-10-22T21:01:00Z\n---\nMe too.\n",
		"issues/" + idA + "/comments/" + idC + ".md": "---\nauthor: bob\ncreated: 2026-10-22T21:02:00Z\n---\nFixed in main.\n",
	}
}

func TestParseValid(t *testing.T) {
	list, err := Parse(validContents())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("issues = %d, want 1", len(list))
	}
	iss := list[0]
	if iss.Title != "It broke" || iss.State != "open" || iss.Author != "keenan" {
		t.Fatalf("bad issue: %+v", iss)
	}
	if len(iss.Labels) != 2 || iss.Labels[0] != "bug" {
		t.Fatalf("labels = %v", iss.Labels)
	}
	if iss.Description != "Steps to reproduce.\n" {
		t.Fatalf("description = %q", iss.Description)
	}
	if len(iss.Comments) != 2 {
		t.Fatalf("comments = %d, want 2", len(iss.Comments))
	}
	// Sorted by id, which is time-ordered.
	if iss.Comments[0].Author != "alice" || iss.Comments[1].Author != "bob" {
		t.Fatalf("comment order: %s then %s", iss.Comments[0].Author, iss.Comments[1].Author)
	}
	if strings.TrimSpace(iss.Comments[0].Body) != "Me too." {
		t.Fatalf("comment body = %q", iss.Comments[0].Body)
	}
}

func TestParseIgnoresUnrelatedFiles(t *testing.T) {
	c := validContents()
	c["README.md"] = "notes about the issues branch\n"
	if _, err := Parse(c); err != nil {
		t.Fatalf("unrelated files should be ignored: %v", err)
	}
}

// TestRenderParseRoundTrip is the format's contract: whatever the writer emits,
// the reader reads back. The titles are the ones that break naive YAML — an
// unquoted `#` truncates, a leading `-` reads as a sequence, `null` reads as
// nothing — which is why free text is always quoted.
func TestRenderParseRoundTrip(t *testing.T) {
	titles := []string{
		"crash on startup",
		"crash on a<b> & c",
		"fix #12 crash",
		"panic: nil map",
		"- not a list",
		"*anchor",
		"null",
		"~",
		"123",
		`it's "quoted"`,
		`path C:\temp`,
		"café ☕ breaks",
		strings.Repeat("long title ", 17) + "end",
	}
	for _, title := range titles {
		iss := &Issue{
			ID:          idA,
			Title:       title,
			State:       "open",
			Author:      "keenan",
			Created:     time.Date(2026, 10, 22, 21, 0, 0, 0, time.UTC),
			Labels:      []string{"bug", "null"},
			Description: "It broke.\n",
		}
		raw, err := renderIssue(iss)
		if err != nil {
			t.Fatalf("%q: render: %v", title, err)
		}
		got, err := Parse(map[string]string{"issues/" + idA + "/issue.md": string(raw)})
		if err != nil {
			t.Fatalf("%q: parse:\n%s\nerror: %v", title, raw, err)
		}
		if got[0].Title != title {
			t.Fatalf("title came back as %q, want %q:\n%s", got[0].Title, title, raw)
		}
		if got[0].Description != "It broke.\n" {
			t.Fatalf("%q: description = %q", title, got[0].Description)
		}
		if len(got[0].Labels) != 2 || got[0].Labels[1] != "null" {
			t.Fatalf("%q: labels = %v", title, got[0].Labels)
		}
	}
}

// TestUnquotedTitleIsRefused: a hand-edit that drops the quotes on a title with
// " # " would otherwise store a shorter title and say nothing.
func TestUnquotedTitleIsRefused(t *testing.T) {
	c := validContents()
	c["issues/"+idA+"/issue.md"] = "---\ntitle: fix #12 crash\nstate: open\nauthor: keenan\n" +
		"created: 2026-10-22T21:00:00Z\n---\nbody\n"
	_, err := Parse(c)
	ve, ok := err.(*ValidationError)
	if !ok {
		t.Fatalf("error is %T, want *ValidationError: %v", err, err)
	}
	if !strings.Contains(err.Error(), "must be double-quoted") {
		t.Fatalf("the refusal does not explain the quotes: %v", ve.Problems)
	}
}

// TestTitleOnOneLine: the writer refuses control characters, so the reader must
// too — otherwise a tree the server accepts is a tree nobody can edit again.
func TestTitleOnOneLine(t *testing.T) {
	c := validContents()
	c["issues/"+idA+"/issue.md"] = "---\ntitle: \"two\\nlines\"\nstate: open\nauthor: keenan\n" +
		"created: 2026-10-22T21:00:00Z\n---\nbody\n"
	if _, err := Parse(c); err == nil {
		t.Fatal("a title with a newline was accepted")
	}
}

func TestValidationFailures(t *testing.T) {
	for name, mutate := range map[string]func(map[string]string){
		"bad ulid directory": func(c map[string]string) {
			c["issues/not-a-ulid/issue.md"] = "---\ntitle: \"x\"\nstate: open\nauthor: k\ncreated: 2026-10-22T21:00:00Z\n---\n"
		},
		"missing issue file": func(c map[string]string) {
			delete(c, "issues/"+idA+"/issue.md")
		},
		"empty title": func(c map[string]string) {
			c["issues/"+idA+"/issue.md"] = "---\ntitle: \"\"\nstate: open\nauthor: k\ncreated: 2026-10-22T21:00:00Z\n---\n"
		},
		"long title": func(c map[string]string) {
			c["issues/"+idA+"/issue.md"] = "---\ntitle: \"" + strings.Repeat("x", 300) + "\"\nstate: open\nauthor: k\ncreated: 2026-10-22T21:00:00Z\n---\n"
		},
		"bad state": func(c map[string]string) {
			c["issues/"+idA+"/issue.md"] = "---\ntitle: \"t\"\nstate: wontfix\nauthor: k\ncreated: 2026-10-22T21:00:00Z\n---\n"
		},
		"missing author": func(c map[string]string) {
			c["issues/"+idA+"/issue.md"] = "---\ntitle: \"t\"\nstate: open\ncreated: 2026-10-22T21:00:00Z\n---\n"
		},
		"bad date": func(c map[string]string) {
			c["issues/"+idA+"/issue.md"] = "---\ntitle: \"t\"\nstate: open\nauthor: k\ncreated: yesterday\n---\n"
		},
		"unknown frontmatter field": func(c map[string]string) {
			c["issues/"+idA+"/issue.md"] = "---\ntitle: \"t\"\nstate: open\nauthor: k\ncreated: 2026-10-22T21:00:00Z\nsneaky: true\n---\n"
		},
		"bad label": func(c map[string]string) {
			c["issues/"+idA+"/issue.md"] = "---\ntitle: \"t\"\nstate: open\nauthor: k\ncreated: 2026-10-22T21:00:00Z\nlabels:\n  - \"Has Spaces\"\n---\n"
		},
		"no frontmatter": func(c map[string]string) {
			c["issues/"+idA+"/issue.md"] = "just text\n"
		},
		"unterminated frontmatter": func(c map[string]string) {
			c["issues/"+idA+"/issue.md"] = "---\ntitle: \"t\"\nstate: open\nauthor: k\ncreated: 2026-10-22T21:00:00Z\nbody\n"
		},
		"comment without frontmatter": func(c map[string]string) {
			c["issues/"+idA+"/comments/"+idB+".md"] = "just text\n"
		},
		"comment unknown field": func(c map[string]string) {
			c["issues/"+idA+"/comments/"+idB+".md"] = "---\nauthor: a\ncreated: 2026-10-22T21:00:00Z\nedited: \"yes\"\n---\nx\n"
		},
		"comment unterminated": func(c map[string]string) {
			c["issues/"+idA+"/comments/"+idB+".md"] = "---\nauthor: a\ncreated: 2026-10-22T21:00:00Z\nx\n"
		},
		"stray file in issue dir": func(c map[string]string) {
			c["issues/"+idA+"/notes.txt"] = "nope"
		},
		"nested too deep": func(c map[string]string) {
			c["issues/"+idA+"/comments/x/y.md"] = "nope"
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := validContents()
			mutate(c)
			if _, err := Parse(c); err == nil {
				t.Fatal("expected a validation error")
			} else if _, ok := err.(*ValidationError); !ok {
				t.Fatalf("error is %T, want *ValidationError: %v", err, err)
			}
		})
	}
}

func TestAllProblemsReported(t *testing.T) {
	c := validContents()
	c["issues/"+idA+"/issue.md"] = "---\ntitle: \"\"\nstate: nope\nauthor: \"\"\ncreated: \"\"\n---\n"
	_, err := Parse(c)
	ve, ok := err.(*ValidationError)
	if !ok {
		t.Fatalf("error is %T: %v", err, err)
	}
	if len(ve.Problems) < 4 {
		t.Fatalf("want several problems, got %d: %v", len(ve.Problems), ve.Problems)
	}
}

func TestULIDAndOrdering(t *testing.T) {
	a, err := NewULID(time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewULID(time.Unix(1700000001, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !ValidULID(a) || !ValidULID(b) {
		t.Fatalf("invalid ulids: %q %q", a, b)
	}
	if a >= b {
		t.Fatalf("ulids do not sort by time: %q >= %q", a, b)
	}
	if ValidULID("lowercase0123456789ABCDEFGH") {
		t.Fatal("lowercase ulid accepted")
	}
}
