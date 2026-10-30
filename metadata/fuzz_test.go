package metadata

import (
	"strings"
	"testing"
)

// The paths a fuzzed document arrives at. They have to satisfy the tree shape the
// loader expects, so only the file contents move.
const (
	fuzzIssuePath   = IssuesDir + "/01M5XCJ4VYKJXTBJXC387WE922/" + issueName
	fuzzCommentPath = IssuesDir + "/01M5XCJ4VYKJXTBJXC387WE922/comments/" + "01M5XCHRQFT0FTM0CJYRYWVD3V" + ".md"
)

// FuzzParseIssue drives the reader that turns repository bytes into an issue. A
// push decides what it sees, so a panic here is an outage and a disagreement
// between reading and writing is worse: the server rewrites the file on every
// edit, and an issue it can read but not write back loses whatever it could not
// express.
//
// The property is therefore a round trip on the accepted inputs only. Refusing is
// always allowed; accepting and then failing to write is not.
func FuzzParseIssue(f *testing.F) {
	for _, seed := range []string{
		"---\ntitle: An example\nauthor: keenan\ncreated: 2026-10-30T00:00:00Z\nstate: open\n---\nA body.\n",
		"---\ntitle: An example\nauthor: keenan\ncreated: 2026-10-30T00:00:00Z\nlabels:\n  - bug\n---\n",
		// A body that starts like frontmatter is the shape that breaks a naive
		// reader, and a title holding a newline is the shape that breaks a writer.
		"---\ntitle: T\nauthor: a\ncreated: 2026-10-30T00:00:00Z\n---\n---\ntitle: inner\n---\n",
		"---\ntitle: 'line one\n  line two'\nauthor: a\ncreated: 2026-10-30T00:00:00Z\n---\n",
		"---\ntitle: T\nauthor: a\ncreated: 2026-10-30T00:00:00Z\n---\r\nbody\r\n",
		"---\ntitle: T\nauthor: a\ncreated: 2026-10-30T00:00:00Z\nstate: wedged\n---\n",
		"---\ntitle: T\ntitle: again\nauthor: a\ncreated: 2026-10-30T00:00:00Z\n---\n",
		"---\ntitle: T\nauthor: a\ncreated: not-a-time\n---\n",
		"---\n---\n",
		"",
		"no frontmatter at all\n",
		"---\ntitle: T\nauthor: a\ncreated: 2026-10-30T00:00:00Z\nlabels: [a, a, a]\n---\nbody\x00with a nul\n",
		"---\ntitle: \xff\xfe\nauthor: a\ncreated: 2026-10-30T00:00:00Z\n---\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		issues, err := ParseIssues(map[string]string{fuzzIssuePath: raw})
		if err != nil {
			return
		}
		if len(issues) != 1 {
			t.Fatalf("one issue file gave %d issues", len(issues))
		}
		iss := issues[0]
		rendered, err := renderIssue(iss)
		if err != nil {
			t.Fatalf("an accepted issue does not render: %v", err)
		}
		again, err := ParseIssues(map[string]string{fuzzIssuePath: string(rendered)})
		if err != nil {
			t.Fatalf("the issue written by renderIssue is refused: %v\n%s", err, rendered)
		}
		if len(again) != 1 {
			t.Fatalf("the issue written by renderIssue loaded as %d issues", len(again))
		}
		got := again[0]
		if got.Title != iss.Title || got.State != iss.State || got.Author != iss.Author {
			t.Fatalf("%q: the round trip changed the header: %+v then %+v", raw, iss, got)
		}
		if !got.Created.Equal(iss.Created) {
			t.Fatalf("%q: created became %s, was %s", raw, got.Created, iss.Created)
		}
		// The writer trims the trailing newlines of a body, so the comparison is on
		// the trimmed form: what matters is that no other byte moves.
		if body := strings.TrimRight(got.Description, "\n"); body != strings.TrimRight(iss.Description, "\n") {
			t.Fatalf("%q: the round trip changed the body: %q then %q", raw, iss.Description, got.Description)
		}
		if strings.Join(got.Labels, ",") != strings.Join(iss.Labels, ",") {
			t.Fatalf("%q: labels became %v, were %v", raw, got.Labels, iss.Labels)
		}
		// Writing an issue twice has to be a fixed point, or every edit rewrites the
		// file and the diff shows work nobody did.
		renderedAgain, err := renderIssue(got)
		if err != nil {
			t.Fatalf("the second write failed: %v", err)
		}
		if string(renderedAgain) != string(rendered) {
			t.Fatalf("%q: writing twice differed:\nfirst:\n%s\nsecond:\n%s", raw, rendered, renderedAgain)
		}
	})
}

// FuzzParseComment is the same property for a comment, which is edited far more
// often than an issue body and holds code blocks, quoted frontmatter, and
// whatever a person pastes.
func FuzzParseComment(f *testing.F) {
	for _, seed := range []string{
		"---\nauthor: keenan\ncreated: 2026-10-30T00:00:00Z\n---\nA reply.\n",
		"---\nauthor: keenan\ncreated: 2026-10-30T00:00:00Z\nreply_to: 01M5XCHRQFT0FTM0CJYRYWVD3V\n---\nA reply.\n",
		"---\nauthor: keenan\ncreated: 2026-10-30T00:00:00Z\ndeleted: true\n---\n",
		"---\nauthor: keenan\ncreated: 2026-10-30T00:00:00Z\npath: a/b.go\nside: right\nline: 12\nblob: 6beaa53\n---\nx\n",
		// A body that looks like frontmatter, and one that ends where the writer
		// puts its delimiter.
		"---\nauthor: a\ncreated: 2026-10-30T00:00:00Z\n---\n---\nauthor: b\ncreated: 2026-10-30T00:00:00Z\n---\n",
		"---\nauthor: a\ncreated: 2026-10-30T00:00:00Z\n---\n```\n---\n```\n",
		"---\nauthor: a\ncreated: 2026-10-30T00:00:00Z\n---\n",
		"---\nauthor: \nauthor: a\ncreated: 2026-10-30T00:00:00Z\n---\n",
		"---\nauthor: a\ncreated: 2026-10-30T00:00:00Z\nline: not a number\n---\n",
		"",
		"---\n---\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		c, problem := ParseComment("01M5XCHRQFT0FTM0CJYRYWVD3V", raw, fuzzCommentPath)
		if problem != "" {
			return
		}
		rendered, err := RenderComment(&c)
		if err != nil {
			t.Fatalf("an accepted comment does not render: %v", err)
		}
		again, problem := ParseComment(c.ID, string(rendered), fuzzCommentPath)
		if problem != "" {
			t.Fatalf("the comment written by RenderComment is refused: %s\n%s", problem, rendered)
		}
		if again.Author != c.Author || again.ReplyTo != c.ReplyTo || again.Deleted != c.Deleted {
			t.Fatalf("%q: the round trip changed the header: %+v then %+v", raw, c, again)
		}
		// A file the server wrote ends with a newline, and Split keeps it in the body.
		// A hand-written file that ends without one is therefore normalized on the
		// first write: the body gains nothing but that newline, which is why the
		// comparison is on the trimmed form. Every caller trims before it writes, so
		// this is the shape of the format, not a difference anyone sees.
		if body := strings.TrimRight(again.Body, "\n"); body != strings.TrimRight(c.Body, "\n") {
			t.Fatalf("%q: the body became %q, was %q", raw, again.Body, c.Body)
		}
		// The fixed point is the real invariant: once the file has been written by the
		// server, reading and writing it again must not change a byte.
		renderedAgain, err := RenderComment(&again)
		if err != nil {
			t.Fatalf("the second write failed: %v", err)
		}
		if string(renderedAgain) != string(rendered) {
			t.Fatalf("%q: writing twice differed:\nfirst:\n%s\nsecond:\n%s", raw, rendered, renderedAgain)
		}
	})
}
