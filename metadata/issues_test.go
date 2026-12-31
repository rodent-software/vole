package metadata

import (
	"errors"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/identity"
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
	t.Parallel()
	list, err := ParseIssues(validContents())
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

func TestParseIssuesSortsCommentsByCreationTime(t *testing.T) {
	t.Parallel()
	const (
		earlyID = "01M5JR2JK29KKMAA1T9MDNTPBZ"
		tieAID  = "01M5JR2JK29KKMAA1T9MDNTPBA"
		tieCID  = "01M5JR2JK29KKMAA1T9MDNTPBC"
	)
	c := map[string]string{
		"issues/" + idA + "/issue.md": validContents()["issues/"+idA+"/issue.md"],
		// The earliest comment has the largest id; the two at 21:03 tie on time.
		"issues/" + idA + "/comments/" + earlyID + ".md": "---\nauthor: early\ncreated: 2026-10-22T21:01:00Z\n---\nEarliest.\n",
		"issues/" + idA + "/comments/" + tieAID + ".md":  "---\nauthor: tie-a\ncreated: 2026-10-22T21:03:00Z\n---\nSame instant, first id.\n",
		"issues/" + idA + "/comments/" + tieCID + ".md":  "---\nauthor: tie-c\ncreated: 2026-10-22T21:03:00Z\n---\nSame instant, second id.\n",
	}
	list, err := ParseIssues(c)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []string
	for _, comment := range list[0].Comments {
		got = append(got, comment.Author)
	}
	want := []string{"early", "tie-a", "tie-c"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("comment order = %v, want %v", got, want)
	}
}

func TestCommentBeforeTieBreaksOnID(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 10, 22, 21, 0, 0, 0, time.UTC)
	if !commentBefore(Comment{ID: "a", Created: base}, Comment{ID: "z", Created: base.Add(time.Second)}) {
		t.Fatal("an earlier timestamp with a larger id did not sort first")
	}
	if commentBefore(Comment{ID: "z", Created: base.Add(time.Second)}, Comment{ID: "a", Created: base}) {
		t.Fatal("a later timestamp with a smaller id sorted first")
	}
	if !commentBefore(Comment{ID: "a", Created: base}, Comment{ID: "z", Created: base}) {
		t.Fatal("same-instant comments did not sort by id")
	}
	if commentBefore(Comment{ID: "z", Created: base}, Comment{ID: "a", Created: base}) {
		t.Fatal("same-instant larger id sorted first")
	}
}

func TestParseIgnoresUnrelatedFiles(t *testing.T) {
	t.Parallel()
	c := validContents()
	c["README.md"] = "notes about the issues branch\n"
	if _, err := ParseIssues(c); err != nil {
		t.Fatalf("unrelated files should be ignored: %v", err)
	}
}

// TestRenderParseRoundTrip is the format's contract: whatever the writer emits,
// the reader reads back. The titles are the ones that break naive YAML — an
// unquoted `#` truncates, a leading `-` reads as a sequence, `null` reads as
// nothing — which is why free text is always quoted.
func TestRenderParseRoundTrip(t *testing.T) {
	t.Parallel()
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
		got, err := ParseIssues(map[string]string{"issues/" + idA + "/issue.md": string(raw)})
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

// TestAssigneesAreAccountNames: an assignee names a person, so the value has to
// be something the roster could issue. Anything else — a capital, a dot, a
// leading @ — is a typo that would render as a filter link to nobody.
func TestAssigneesAreAccountNames(t *testing.T) {
	t.Parallel()
	// Build the files the way a writer would, so the validator is what refuses
	// rather than YAML refusing to parse the line first.
	mk := func(assignees ...string) map[string]string {
		d := NewDoc()
		d.Text("title", "assigned")
		d.Word("state", "open")
		d.Word("author", "keenan")
		d.Word("created", "2026-10-22T21:00:00Z")
		d.List("assignees", assignees)
		raw, err := d.Bytes("body\n")
		if err != nil {
			t.Fatal(err)
		}
		c := validContents()
		c["issues/"+idA+"/issue.md"] = string(raw)
		return c
	}

	list, err := ParseIssues(mk("wilbur", "keenan"))
	if err != nil {
		t.Fatalf("valid assignees refused: %v", err)
	}
	if got := list[0].Assignees; len(got) != 2 || got[0] != "keenan" || got[1] != "wilbur" {
		t.Fatalf("assignees = %v, want sorted [keenan wilbur]", got)
	}

	for _, bad := range []string{"Wilbur", "wil.bur", "@wilbur", "w", strings.Repeat("a", 33), "wil bur"} {
		_, err := ParseIssues(mk(bad))
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("%q was accepted: %v", bad, err)
		}
		if !strings.Contains(ve.Problems[0], "invalid assignee") || !strings.Contains(ve.Problems[0], bad) {
			t.Fatalf("%q: unhelpful refusal: %v", bad, ve.Problems)
		}
	}
}

// TestAssigneeRuleMatchesAccountNames keeps the format's copy of the roster's
// name rule honest. A name the roster would accept but an issue would reject
// (or the reverse) is a bug that only shows up as a rejected push.
func TestAssigneeRuleMatchesAccountNames(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"keenan", "wilbur-2", "a_b", "x1", "@keenan", "Keenan", "a.b",
		"a", strings.Repeat("a", 32), strings.Repeat("a", 33), "with space"} {
		want := identity.ValidateName(s) == nil
		if got := assigneeRE.MatchString(s); got != want {
			t.Fatalf("%q: issue format says %v, roster says %v", s, got, want)
		}
	}
}

// TestAssigneeRoundTrip: what the writer emits is what the reader reads, and the
// list is written sorted so an assignment is one added line.
func TestAssigneeRoundTrip(t *testing.T) {
	t.Parallel()
	iss := &Issue{
		ID:          idA,
		Title:       "assigned",
		State:       "open",
		Author:      "keenan",
		Created:     time.Date(2026, 10, 22, 21, 0, 0, 0, time.UTC),
		Assignees:   []string{"wilbur", "keenan"},
		Description: "body\n",
	}
	raw, err := renderIssue(iss)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "assignees:\n  - keenan\n  - wilbur\n") {
		t.Fatalf("assignees not written sorted, one per line:\n%s", raw)
	}
	got, err := ParseIssues(map[string]string{"issues/" + idA + "/issue.md": string(raw)})
	if err != nil {
		t.Fatalf("parse: %v\n%s", raw, err)
	}
	if len(got[0].Assignees) != 2 || got[0].Assignees[0] != "keenan" || got[0].Assignees[1] != "wilbur" {
		t.Fatalf("assignees came back as %v", got[0].Assignees)
	}
}

// TestAnchorRoundTrips: an anchored comment is four extra fields on the same file
// shape, and the writer and reader have to agree about all of them.
func TestAnchorRoundTrips(t *testing.T) {
	t.Parallel()
	c := &Comment{
		ID:      idB,
		Author:  "keenan",
		Created: time.Date(2026, 10, 23, 9, 0, 0, 0, time.UTC),
		Body:    "this line is wrong\n",
		Anchor: &Anchor{
			Path: "hook/hook.go",
			Side: "new",
			Line: 412,
			Blob: "0123456789abcdef0123456789abcdef01234567",
		},
	}
	raw, err := RenderReviewComment(c)
	if err != nil {
		t.Fatal(err)
	}
	got, prob := ParseReviewComment(idB, string(raw), "issues/"+idA+"/comments/"+idB+".md")
	if prob != "" {
		t.Fatalf("parse: %s\n%s", prob, raw)
	}
	if got.Anchor == nil {
		t.Fatalf("the anchor was lost:\n%s", raw)
	}
	if *got.Anchor != *c.Anchor {
		t.Fatalf("anchor = %+v, want %+v", *got.Anchor, *c.Anchor)
	}
	// A comment with no anchor stays a comment with no anchor.
	plain, err := RenderComment(&Comment{ID: idC, Author: "keenan", Created: c.Created, Body: "hi\n"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "path:") {
		t.Fatalf("an anchorless comment grew an anchor:\n%s", plain)
	}
}

// TestAnchorMustBeWhole: half an anchor, or one pointing outside the repository,
// is a mistake that would render as a link to nowhere.
func TestAnchorMustBeWhole(t *testing.T) {
	t.Parallel()
	const blob = "0123456789abcdef0123456789abcdef01234567"
	cases := []struct{ name, head string }{
		{"line alone", "author: keenan\ncreated: 2026-10-23T09:00:00Z\nline: 4\n"},
		{"path without line", "author: keenan\ncreated: 2026-10-23T09:00:00Z\npath: a.go\nside: new\n"},
		{"bad side", "author: keenan\ncreated: 2026-10-23T09:00:00Z\npath: a.go\nside: middle\nline: 4\nblob: " + blob + "\n"},
		{"line zero", "author: keenan\ncreated: 2026-10-23T09:00:00Z\npath: a.go\nside: new\nline: 0\nblob: " + blob + "\n"},
		{"short blob", "author: keenan\ncreated: 2026-10-23T09:00:00Z\npath: a.go\nside: new\nline: 4\nblob: abc123\n"},
		{"absolute path", "author: keenan\ncreated: 2026-10-23T09:00:00Z\npath: /etc/passwd\nside: new\nline: 4\nblob: " + blob + "\n"},
		{"escaping path", "author: keenan\ncreated: 2026-10-23T09:00:00Z\npath: ../secret\nside: new\nline: 4\nblob: " + blob + "\n"},
	}
	for _, c := range cases {
		_, prob := ParseComment(idB, "---\n"+c.head+"---\nbody\n", "changes/"+idA+"/comments/"+idB+".md")
		if prob == "" {
			t.Fatalf("%s was accepted", c.name)
		}
		if !strings.Contains(prob, "comments/"+idB+".md") {
			t.Fatalf("%s: refusal does not name the file: %s", c.name, prob)
		}
	}
}

// TestAuthorOfReadsAnyMetadataFile: the hook asks this before letting anybody
// change a comment, so it has to read an author out of a file whose other fields
// belong to a different entity — an issue file's title, state and labels are not
// the reader's business.
func TestAuthorOfReadsAnyMetadataFile(t *testing.T) {
	t.Parallel()
	comment := "---\nauthor: wilbur\ncreated: 2026-10-22T21:01:00Z\n---\nwords\n"
	if got, err := AuthorOf([]byte(comment)); err != nil || got != "wilbur" {
		t.Fatalf("comment author = %q, %v", got, err)
	}
	issue := "---\ntitle: \"bug\"\nstate: open\nauthor: keenan\ncreated: 2026-10-22T21:00:00Z\n" +
		"labels:\n  - bug\nassignees:\n  - wilbur\n---\nbody\n"
	if got, err := AuthorOf([]byte(issue)); err != nil || got != "keenan" {
		t.Fatalf("issue author = %q, %v", got, err)
	}
	if _, err := AuthorOf([]byte("---\ncreated: 2026-10-22T21:00:00Z\n---\nbody\n")); err == nil {
		t.Fatal("a file with no author was accepted")
	}
	if _, err := AuthorOf([]byte("no frontmatter\n")); err == nil {
		t.Fatal("a file with no frontmatter was accepted")
	}
}

// TestCommentPathMatchesTheReader: the writer and the validator have to agree
// about where a comment lives, or an edit commits to a path nobody reads.
func TestCommentPathMatchesTheReader(t *testing.T) {
	t.Parallel()
	path := IssueCommentPath(idA, idB)
	if path != "issues/"+idA+"/comments/"+idB+".md" {
		t.Fatalf("path = %q", path)
	}
	if !IsIssueCommentPath(path) {
		t.Fatal("a comment path was not recognised")
	}
	if IsIssueCommentPath("issues/" + idA + "/issue.md") {
		t.Fatal("an issue file was mistaken for a comment")
	}
	if IsIssueCommentPath("changes/" + idA + "/change.md") {
		t.Fatal("a request file was mistaken for a comment")
	}
}

// TestUnquotedTitleIsRefused: a hand-edit that drops the quotes on a title with
// " # " would otherwise store a shorter title and say nothing.
func TestUnquotedTitleIsRefused(t *testing.T) {
	t.Parallel()
	c := validContents()
	c["issues/"+idA+"/issue.md"] = "---\ntitle: fix #12 crash\nstate: open\nauthor: keenan\n" +
		"created: 2026-10-22T21:00:00Z\n---\nbody\n"
	_, err := ParseIssues(c)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error is %T, want *ValidationError: %v", err, err)
	}
	if !strings.Contains(err.Error(), "must be double-quoted") {
		t.Fatalf("the refusal does not explain the quotes: %v", ve.Problems)
	}
}

// TestTitleOnOneLine: the writer refuses control characters, so the reader must
// too — otherwise a tree the server accepts is a tree nobody can edit again.
func TestTitleOnOneLine(t *testing.T) {
	t.Parallel()
	c := validContents()
	c["issues/"+idA+"/issue.md"] = "---\ntitle: \"two\\nlines\"\nstate: open\nauthor: keenan\n" +
		"created: 2026-10-22T21:00:00Z\n---\nbody\n"
	if _, err := ParseIssues(c); err == nil {
		t.Fatal("a title with a newline was accepted")
	}
}

func TestValidationFailures(t *testing.T) {
	t.Parallel()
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
			if _, err := ParseIssues(c); err == nil {
				t.Fatal("expected a validation error")
			} else if !errors.As(err, new(*ValidationError)) {
				t.Fatalf("error is %T, want *ValidationError: %v", err, err)
			}
		})
	}
}

func TestAllProblemsReported(t *testing.T) {
	t.Parallel()
	c := validContents()
	c["issues/"+idA+"/issue.md"] = "---\ntitle: \"\"\nstate: nope\nauthor: \"\"\ncreated: \"\"\n---\n"
	_, err := ParseIssues(c)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error is %T: %v", err, err)
	}
	if len(ve.Problems) < 4 {
		t.Fatalf("want several problems, got %d: %v", len(ve.Problems), ve.Problems)
	}
}
