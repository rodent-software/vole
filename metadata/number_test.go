package metadata

import (
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
)

const (
	numIssueA   = "01M5JR2JK29KKMAA1T9MDNTPBP"
	numIssueB   = "01M5N1PRC4GJPZNEEG8PR8J4D6"
	numIssueC   = "01M5Z58NQARS4QCR9K4EWFNKNC"
	numRequestA = "01M5XCHRQFT0FTM0CJYRYWVD3V"
	numRequestB = "01M5XCHYYYWCWZPFDWC8RS3X6X"
)

// One sequence covers both kinds, and the order is the order the commits landed.
func TestRankAdditionsNumbersBothKinds(t *testing.T) {
	t.Parallel()
	n := RankAdditions([][]string{
		{"issues/" + numIssueA + "/issue.md"},
		{"requests/" + numRequestA + "/request.md"},
		{"issues/" + numIssueB + "/issue.md"},
	})
	for want, id := range map[int]string{1: numIssueA, 2: numRequestA, 3: numIssueB} {
		got, _, ok := n.At(want)
		if !ok || got != id {
			t.Fatalf("#%d = %q (ok=%v), want %q", want, got, ok, id)
		}
	}
	if kind := n.Kind(numRequestA); kind != KindRequest {
		t.Fatalf("kind = %q, want %q", kind, KindRequest)
	}
	if kind := n.Kind(numIssueA); kind != KindIssue {
		t.Fatalf("kind = %q, want %q", kind, KindIssue)
	}
	if n.Len() != 3 {
		t.Fatalf("len = %d, want 3", n.Len())
	}
}

// A bulk import is one commit holding several entities. Their ULIDs order them,
// because a ULID starts with its timestamp, so the result does not depend on the
// order git happens to print paths in.
func TestRankAdditionsOrdersABatchByULID(t *testing.T) {
	t.Parallel()
	batch := []string{
		"requests/" + numRequestB + "/request.md",
		"issues/" + numIssueC + "/issue.md",
		"issues/" + numIssueA + "/issue.md",
	}
	n := RankAdditions([][]string{batch})
	want := []string{numIssueA, numRequestB, numIssueC} // 01M5JR… < 01M5XC… < 01M5Z5…
	for i, id := range want {
		if got, _, ok := n.At(i + 1); !ok || got != id {
			t.Fatalf("#%d = %q (ok=%v), want %q", i+1, got, ok, id)
		}
	}
}

// Only the file that creates the entity takes a number. A comment, an approval, or
// an edit in the same commit must not consume one or renumber anything.
func TestRankAdditionsIgnoresNonCreationPaths(t *testing.T) {
	t.Parallel()
	n := RankAdditions([][]string{
		{"issues/" + numIssueA + "/issue.md"},
		{
			"issues/" + numIssueA + "/comments/" + numIssueB + ".md",
			"requests/" + numRequestA + "/approvals/keenan.md",
			"runs/" + numIssueC + "/1/record.md",
		},
		{"issues/" + numIssueA + "/issue.md"}, // an edit is not an addition, but a bug would look like one
	})
	if n.Len() != 1 {
		t.Fatalf("len = %d, want 1", n.Len())
	}
	if got, _ := n.Of(numIssueA); got != 1 {
		t.Fatalf("#%d for the issue, want 1", got)
	}
	if _, ok := n.Of(numIssueB); ok {
		t.Fatal("a comment id was numbered")
	}
}

// A path that is deleted and re-added keeps its first number: `#1` must not come
// to mean a different issue because someone restored a file.
func TestRankAdditionsKeepsTheFirstNumberForAReAddedPath(t *testing.T) {
	t.Parallel()
	n := RankAdditions([][]string{
		{"issues/" + numIssueA + "/issue.md"},
		{"issues/" + numIssueB + "/issue.md"},
		{"issues/" + numIssueA + "/issue.md"},
	})
	if got, _ := n.Of(numIssueA); got != 1 {
		t.Fatalf("#%d for the re-added issue, want 1", got)
	}
	if got, _ := n.Of(numIssueB); got != 2 {
		t.Fatalf("#%d for the later issue, want 2", got)
	}
}

func TestParseNumber(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"1", "42", "999999999", "#42", " #42 "} {
		if n, good := ParseNumber(ok); !good || n < 1 {
			t.Fatalf("ParseNumber(%q) = %d, %v", ok, n, good)
		}
	}
	// A 26-character ULID is never read as an alias, even in the impossible case
	// of it being all digits: the length alone decides.
	for _, bad := range []string{"0", "", "007x", "1234567890", "01M5JR2JK29KKMAA1T9MDNTPBP", "-1"} {
		if _, good := ParseNumber(bad); good {
			t.Fatalf("ParseNumber(%q) was accepted", bad)
		}
	}
}

// The numbers come from history: an edit does not move them, and a deleted entity
// keeps the number no one else may take.
func TestLoadNumbersFollowsHistory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	tree, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := g.CommitTree(tree, "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(Ref, seed); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	first, err := NewIssue("First", "", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, first, "keenan"); err != nil {
		t.Fatal(err)
	}
	req, err := NewRequest("Land it", "", "keenan", "main", seed, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	second, err := NewIssue("Second", "", "keenan", nil, nil, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, second, "keenan"); err != nil {
		t.Fatal(err)
	}

	nums, err := LoadNumbers(g, Ref)
	if err != nil {
		t.Fatal(err)
	}
	for want, id := range map[int]string{1: first.ID, 2: req.ID, 3: second.ID} {
		if got, _, ok := nums.At(want); !ok || got != id {
			t.Fatalf("#%d = %q (ok=%v), want %q", want, got, ok, id)
		}
	}

	// Closing the first issue is an edit, so the numbering must not move.
	if _, err := SetIssueState(g, first.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	nums, err = LoadNumbers(g, Ref)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := nums.Of(first.ID); got != 1 {
		t.Fatalf("#%d after closing, want 1", got)
	}

	// Deleting the middle entity leaves its number spent.
	if _, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		delete(files, "requests/"+req.ID+"/request.md")
		return nil
	}, "delete a request", "keenan"); err != nil {
		t.Fatal(err)
	}
	nums, err = LoadNumbers(g, Ref)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, ok := nums.At(2); !ok || got != req.ID {
		t.Fatalf("#2 = %q (ok=%v) after deletion, want %q", got, ok, req.ID)
	}
	third, err := NewIssue("Third", "", "keenan", nil, nil, now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, third, "keenan"); err != nil {
		t.Fatal(err)
	}
	nums, err = LoadNumbers(g, Ref)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := nums.Of(third.ID); got != 4 {
		t.Fatalf("#%d for the issue created after a deletion, want 4", got)
	}
}
