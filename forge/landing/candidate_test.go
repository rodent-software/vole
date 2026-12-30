package landing

// The combined result has one identity: the ref name carries the request and the
// two tips, so asking twice reuses the commit and a moved base makes the old one
// stale without any bookkeeping.

import (
	"strings"
	"testing"

	"rodent.software/vole/metadata"
)

func TestCandidateIsPublishedAndReused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "a.md", "one\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "b.md", "feature\n", "head")
	moved := f.commit(base, "c.md", "other\n", "base moved")
	if err := f.g.UpdateRef("refs/heads/main", moved); err != nil {
		t.Fatal(err)
	}
	id := f.review("keenan", head, "reviewer")
	req, err := metadata.GetRequest(f.g, id)
	if err != nil {
		t.Fatal(err)
	}

	c, conflicts, err := EnsureCandidate(f.g, req, moved, head)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if len(conflicts) > 0 {
		t.Fatalf("conflicts = %v", conflicts)
	}
	if c.Ref != CandidateRef(req, moved, head) || !strings.HasPrefix(c.Ref, CandidateRoot) {
		t.Fatalf("ref = %q, want the candidate namespace", c.Ref)
	}
	tip, err := f.g.RevParseRaw(c.Ref)
	if err != nil || tip != c.SHA {
		t.Fatalf("ref tip = %q, %v; want %s", tip, err, c.SHA)
	}
	parents, err := f.g.CommitParents(c.SHA)
	if err != nil {
		t.Fatal(err)
	}
	if len(parents) != 2 || parents[0] != moved || parents[1] != head {
		t.Fatalf("parents = %v, want [%s %s]", parents, moved, head)
	}

	// The same question has one answer, not a new commit every time.
	again, _, err := EnsureCandidate(f.g, req, moved, head)
	if err != nil || again.SHA != c.SHA {
		t.Fatalf("ensure twice = %v, %v; want the same commit %s", again, err, c.SHA)
	}
	found, ok, err := LookupCandidateAt(f.g, req, moved, head)
	if err != nil || !ok || found.SHA != c.SHA {
		t.Fatalf("lookup = %+v, %v, %v; want %s", found, ok, err, c.SHA)
	}

	// A further base move is a different landing, so the old result is not it.
	movedAgain := f.commit(moved, "d.md", "third\n", "base moved again")
	if err := f.g.UpdateRef("refs/heads/main", movedAgain); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := LookupCandidateAt(f.g, req, movedAgain, head); err != nil || ok {
		t.Fatalf("the old result matched a new base: ok=%t err=%v", ok, err)
	}
	next, conflicts, err := EnsureCandidate(f.g, req, movedAgain, head)
	if err != nil || len(conflicts) > 0 {
		t.Fatalf("ensure for the new base: %v %v", err, conflicts)
	}
	if next.SHA == c.SHA {
		t.Fatal("a new base reused the old combined result")
	}
	parents, err = f.g.CommitParents(next.SHA)
	if err != nil {
		t.Fatal(err)
	}
	if len(parents) != 2 || parents[0] != movedAgain || parents[1] != head {
		t.Fatalf("new parents = %v, want [%s %s]", parents, movedAgain, head)
	}
}

func TestCandidateConflictPublishesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "a.md", "one\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "a.md", "branch\n", "branch edit")
	moved := f.commit(base, "a.md", "base edit\n", "base edit")
	if err := f.g.UpdateRef("refs/heads/main", moved); err != nil {
		t.Fatal(err)
	}
	id := f.review("keenan", head, "reviewer")
	req, err := metadata.GetRequest(f.g, id)
	if err != nil {
		t.Fatal(err)
	}
	c, conflicts, err := EnsureCandidate(f.g, req, moved, head)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if c != nil || len(conflicts) == 0 {
		t.Fatalf("conflicting merge = %+v, %v; want conflicts and no candidate", c, conflicts)
	}
	if refs, err := CandidateRefs(f.g, req.ID); err != nil {
		t.Fatal(err)
	} else if len(refs) != 0 {
		t.Fatalf("a conflict published refs: %v", refs)
	}
}

func TestParseCandidateRef(t *testing.T) {
	t.Parallel()
	const reqID = "01M6Z05K5PM58EE3H6VE2P2EYD"
	const base = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const head = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	for _, ref := range []string{
		CandidateRoot + reqID + "/" + base + "-" + head,
		CandidateRoot + "contrib/alice/" + reqID + "/" + base + "-" + head,
	} {
		gotReq, gotBase, gotHead, ok := ParseCandidateRef(ref)
		if !ok || gotReq != reqID || gotBase != base || gotHead != head {
			t.Fatalf("ParseCandidateRef(%q) = %q %q %q %t", ref, gotReq, gotBase, gotHead, ok)
		}
	}
	for _, ref := range []string{
		"",
		"refs/heads/main",
		CandidateRoot,
		CandidateRoot + reqID,
		CandidateRoot + reqID + "/only-base",
		CandidateRoot + "contrib/alice/" + reqID,
	} {
		if _, _, _, ok := ParseCandidateRef(ref); ok {
			t.Fatalf("ParseCandidateRef(%q) accepted a malformed ref", ref)
		}
	}
}
