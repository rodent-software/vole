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
		"issues/" + idA + "/meta.json":               `{"title":"It broke","state":"open","author":"keenan","created":"2026-10-22T21:00:00Z","labels":["bug","needs-repro"]}`,
		"issues/" + idA + "/description.md":          "Steps to reproduce.\n",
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

func TestValidationFailures(t *testing.T) {
	for name, mutate := range map[string]func(map[string]string){
		"bad ulid directory": func(c map[string]string) {
			c["issues/not-a-ulid/meta.json"] = `{"title":"x","state":"open","author":"k","created":"2026-10-22T21:00:00Z"}`
		},
		"missing meta": func(c map[string]string) {
			c["issues/"+idA+"/description.md"] = "orphan\n"
			delete(c, "issues/"+idA+"/meta.json")
		},
		"empty title": func(c map[string]string) {
			c["issues/"+idA+"/meta.json"] = `{"title":"  ","state":"open","author":"k","created":"2026-10-22T21:00:00Z"}`
		},
		"long title": func(c map[string]string) {
			c["issues/"+idA+"/meta.json"] = `{"title":"` + strings.Repeat("x", 300) + `","state":"open","author":"k","created":"2026-10-22T21:00:00Z"}`
		},
		"bad state": func(c map[string]string) {
			c["issues/"+idA+"/meta.json"] = `{"title":"t","state":"wontfix","author":"k","created":"2026-10-22T21:00:00Z"}`
		},
		"missing author": func(c map[string]string) {
			c["issues/"+idA+"/meta.json"] = `{"title":"t","state":"open","created":"2026-10-22T21:00:00Z"}`
		},
		"bad date": func(c map[string]string) {
			c["issues/"+idA+"/meta.json"] = `{"title":"t","state":"open","author":"k","created":"yesterday"}`
		},
		"unknown meta field": func(c map[string]string) {
			c["issues/"+idA+"/meta.json"] = `{"title":"t","state":"open","author":"k","created":"2026-10-22T21:00:00Z","sneaky":true}`
		},
		"bad label": func(c map[string]string) {
			c["issues/"+idA+"/meta.json"] = `{"title":"t","state":"open","author":"k","created":"2026-10-22T21:00:00Z","labels":["Has Spaces"]}`
		},
		"comment without frontmatter": func(c map[string]string) {
			c["issues/"+idA+"/comments/"+idB+".md"] = "just text\n"
		},
		"comment unknown field": func(c map[string]string) {
			c["issues/"+idA+"/comments/"+idB+".md"] = "---\nauthor: a\ncreated: 2026-10-22T21:00:00Z\nedited: yes\n---\nx\n"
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
	c["issues/"+idA+"/meta.json"] = `{"title":"","state":"nope","author":"","created":""}`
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
