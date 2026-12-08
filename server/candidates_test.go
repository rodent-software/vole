package server_test

// A landing whose base moved must test the tree it writes, and a merger must not
// have to click twice while that test runs.

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/metadata"
)

func TestNonFastForwardLandingWaitsForTheCombinedResult(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	writerKey := f.addWriter(t)
	f.publish(f.repo)

	workflow := "version: 1\njobs:\n  test:\n    image: paca://forge.example.com/paca/images/alpine:3.22\n    platform: linux\n    architecture: amd64\n    steps:\n      - run: echo ok\n"
	if _, errs, err := f.git(workRepo(t, workflowFile(workflow)),
		"push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	// The reviewed head, green on its own branch.
	feature, head := f.cloneWithChange(t, map[string]string{"a.md": "feature\n"}, "feature")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool { return r.SHA == head })
	runUntil(t, f, func() bool { return runSucceeded(f, head) })

	// Somebody else lands first, so the approved head is no longer a fast-forward.
	moveDir, moved := f.cloneWithChange(t, map[string]string{"b.md": "base\n"}, "base move")
	if _, errs, err := f.git(moveDir, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("base move: %s", errs)
	}
	f.openAndApprove(t, head, "wilbur")

	// The merger asks for the landing before the combined result exists. This is
	// what the Merge button does when the click arrives early.
	if err := f.srv.Runs.ArmAutoMerge(f.repo, reqID, f.ownerID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	candidate := f.waitForRun(t, 25*time.Second, func(r *runs.Run) bool {
		return strings.HasPrefix(r.Ref, "refs/vole/candidates/") && r.Branch == "main"
	})
	if candidate.SHA == head || candidate.SHA == moved {
		t.Fatalf("combined result %s is not a merge of the two tips", candidate.SHA)
	}
	parents, err := m.Git().CommitParents(candidate.SHA)
	if err != nil {
		t.Fatal(err)
	}
	if len(parents) != 2 || parents[0] != moved || parents[1] != head {
		t.Fatalf("combined parents = %v, want [%s %s]", parents, moved, head)
	}

	// Run whichever jobs are queued (the base move's, then the combined result's)
	// until the combined result is green.
	runUntil(t, f, func() bool { return runSucceeded(f, candidate.SHA) })

	deadline := time.Now().Add(25 * time.Second)
	for {
		tip, err := m.Git().RevParse("refs/heads/main")
		if err != nil {
			t.Fatal(err)
		}
		if tip == candidate.SHA {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("main = %s after the combined result passed; want %s", tip, candidate.SHA)
		}
		time.Sleep(25 * time.Millisecond)
	}
	// The landing is the merge, so both sides are present in the tree that landed.
	for _, name := range []string{"a.md", "b.md"} {
		if _, err := m.Git().BlobAt(candidate.SHA, name); err != nil {
			t.Fatalf("landed tree is missing %s: %v", name, err)
		}
	}
	req, err := metadata.GetRequest(m.Git(), reqID)
	if err != nil {
		t.Fatal(err)
	}
	if req.State != "merged" || req.MergedHead != candidate.SHA {
		t.Fatalf("request = %s at %s; want merged at %s", req.State, req.MergedHead, candidate.SHA)
	}
}

// runUntil runs one queued job at a time until done reports true. The runner is
// --once, so a test that has more than one queued job has to ask more than once.
func runUntil(t *testing.T, f *fixture, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatal("the queued job did not finish")
		}
		f.runOnce(t)
		time.Sleep(20 * time.Millisecond)
	}
}

func runSucceeded(f *fixture, sha string) bool {
	list, err := f.srv.Runs.Recent(f.repo, 100)
	if err != nil {
		return false
	}
	for _, r := range list {
		if r.SHA == sha && r.Status == runs.StatusSuccess {
			return true
		}
	}
	return false
}
