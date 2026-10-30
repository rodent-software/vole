package metadata

import (
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
)

// limitsRepo is a bare repository with an empty metadata branch.
func limitsRepo(t *testing.T) *git.Repo {
	t.Helper()
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	seed, err := g.CommitTree(mustTree(t, g), "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(Ref, seed); err != nil {
		t.Fatal(err)
	}
	return g
}

// putIssueFile writes raw issue bytes exactly as a hand-edited push would, which
// is the only way to produce a metadata branch the writers would have refused.
func putIssueFile(t *testing.T, g *git.Repo, path string, body []byte) string {
	t.Helper()
	commit, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		files[path] = body
		return nil
	}, "issue: hand written", "keenan")
	if err != nil {
		t.Fatal(err)
	}
	return commit
}

func issueDoc(title, author, body string) []byte {
	return []byte("---\nid: 01M5JR2JK29KKMAA1T9MDNTPBZ\ntitle: " + title +
		"\nstate: open\nauthor: " + author + "\ncreated: 2026-10-27T12:00:00Z\n---\n\n" + body)
}

// TestLoadIssuesRefusesAnOversizedFile is the read-side half of the limit: an
// anonymous page render must not allocate a file a contributor pushed. Before
// the cap, LoadIssues read every blob in the tree in full.
func TestLoadIssuesRefusesAnOversizedFile(t *testing.T) {
	t.Parallel()
	g := limitsRepo(t)
	huge := strings.Repeat("x", MaxFileBytes+1)
	putIssueFile(t, g, IssuesDir+"/01M5JR2JK29KKMAA1T9MDNTPBZ/issue.md",
		issueDoc("huge", "keenan", huge))

	_, err := LoadIssues(g, Ref)
	if err == nil {
		t.Fatal("LoadIssues read a file past MaxFileBytes")
	}
	if !strings.Contains(err.Error(), "limit") {
		t.Fatalf("refusal did not name the limit: %v", err)
	}
}

// TestLoadRequestsRefusesAnOversizedFile is the same rule for change requests,
// which had no entry cap at all before this.
func TestLoadRequestsRefusesAnOversizedFile(t *testing.T) {
	t.Parallel()
	g := limitsRepo(t)
	huge := strings.Repeat("x", MaxFileBytes+1)
	putIssueFile(t, g, RequestsDir+"/01M5JR2JK29KKMAA1T9MDNTPBZ/request.md",
		[]byte("---\nid: 01M5JR2JK29KKMAA1T9MDNTPBZ\ntitle: huge\nauthor: keenan\nbase: main\nhead: "+
			strings.Repeat("a", 40)+"\ncreated: 2026-10-27T12:00:00Z\n---\n\n"+huge))

	if _, err := LoadRequests(g, Ref); err == nil {
		t.Fatal("LoadRequests read a file past MaxFileBytes")
	}
}

// TestValidateIssuesRefusesAnOversizedTree is the push-side half: pre-receive
// runs this on the pushed commit, so the author learns why instead of finding
// that the issue list stopped loading.
func TestValidateIssuesRefusesAnOversizedTree(t *testing.T) {
	t.Parallel()
	g := limitsRepo(t)
	commit := putIssueFile(t, g, IssuesDir+"/01M5JR2JK29KKMAA1T9MDNTPBZ/issue.md",
		issueDoc("huge", "keenan", strings.Repeat("x", MaxFileBytes+1)))

	problems := ValidateIssues(g, commit)
	if len(problems) == 0 {
		t.Fatal("ValidateIssues accepted a file past MaxFileBytes")
	}
	if !strings.Contains(problems[0], "limit") {
		t.Fatalf("rejection did not name the limit: %v", problems)
	}
}

// TestOversizedBodyIsNotWritten keeps the CLI and the web form in step with the
// push boundary: a body that cannot be pushed should not be committable either.
func TestOversizedBodyIsNotWritten(t *testing.T) {
	t.Parallel()
	iss, err := NewIssue("title", strings.Repeat("x", MaxBodyBytes+1), "keenan", nil, nil,
		time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateIssueForWrite(iss); err == nil {
		t.Fatal("an oversized issue body passed local validation")
	}
	if _, err := NewIssueComment(strings.Repeat("x", MaxBodyBytes+1), "keenan", time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("an oversized comment body passed local validation")
	}
	if _, err := NewRequestComment(strings.Repeat("x", MaxBodyBytes+1), "keenan", time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("an oversized request comment passed local validation")
	}
}

// TestParseRefusesOversizedBody covers a body that arrives in a file rather than
// through a writer: the parse path is what pre-receive uses.
func TestParseRefusesOversizedBody(t *testing.T) {
	t.Parallel()
	_, prob := ParseComment("01M5JR2JK29KKMAA1T9MDNTPBZ",
		"---\nauthor: keenan\ncreated: 2026-10-27T12:00:00Z\n---\n\n"+strings.Repeat("x", MaxBodyBytes+1),
		"issues/01M5JR2JK29KKMAA1T9MDNTPBZ/comments/01M5JR2JK29KKMAA1T9MDNTPBZ.md")
	if prob == "" {
		t.Fatal("ParseComment accepted a body past MaxBodyBytes")
	}
}

// TestLoadRequestsReadsEveryFile guards the batched read of the metadata tree:
// many requests and comments come back complete, and two files with identical
// bytes (one object in the pack, two paths in the tree) each get their content.
// The list page reads this tree on every render, so the loader is also the place
// where a per-file git process would show up as a page that costs as much as the
// repository has issues.
func TestLoadRequestsReadsEveryFile(t *testing.T) {
	t.Parallel()
	g := limitsRepo(t)

	const n = 12
	// One character distinguishes the ids, which keeps every id a well-formed
	// ULID of the same length.
	const ulidPrefix = "01M5JR2JK29KKMAA1T9MDNTRB"
	id := func(i int) string {
		return ulidPrefix + string("0123456789ABCDEFGHJKMNPQRSTVWXYZ"[i])
	}
	files := map[string][]byte{}
	for i := 0; i < n; i++ {
		// Odd and even requests share a body, so their request.md files are the
		// same object under different paths.
		body := requestBody(headSHA)
		if i%2 == 1 {
			body = requestBody(sideSHA)
		}
		files[RequestsDir+"/"+id(i)+"/request.md"] = []byte(body)
		files[RequestsDir+"/"+id(i)+"/comments/"+id(i+n)+".md"] = []byte(
			"---\nauthor: keenan\ncreated: 2026-10-22T22:00:00Z\n---\n\ncomment " + string('a'+rune(i)) + "\n")
	}
	if _, err := git.CommitFiles(g, Ref, func(f map[string][]byte) error {
		for path, body := range files {
			f[path] = body
		}
		return nil
	}, "requests: batch", "keenan"); err != nil {
		t.Fatal(err)
	}

	list, err := LoadRequests(g, Ref)
	if err != nil {
		t.Fatalf("LoadRequests: %v", err)
	}
	if len(list) != n {
		t.Fatalf("got %d requests, want %d", len(list), n)
	}
	for _, req := range list {
		if len(req.Comments) != 1 {
			t.Fatalf("%s has %d comments, want 1", req.ID, len(req.Comments))
		}
		if req.Title != "Land the retry" {
			t.Fatalf("%s title = %q", req.ID, req.Title)
		}
	}
}
