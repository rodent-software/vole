package server_test

// A landing whose base moved must test the tree it writes, and a merger must not
// have to click twice while that test runs.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

func TestNonFastForwardLandingWaitsForTheCombinedResult(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	writerKey := f.addWriter(t)
	f.publish(f.repo)

	workflow := "version: 1\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo ok\n"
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

// A combined result resolves cross-repository images from public sources only.
// Even when the change request's author owns the private source repository, only
// the unrelated local-image job is queued and the remote job is skipped.
func TestCombinedResultRejectsPrivateImageSource(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_ = f.addWriter(t)
	f.publish(f.repo)
	secretRepo, err := f.srv.Repos.Create("secretimg", repo.CreateOptions{Owner: f.ownerID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secretRepo); err != nil {
		t.Fatal(err)
	}
	const definition = `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo combined-private-image
`
	imageWork := workRepo(t, map[string]string{".vole/images/agent.yaml": definition})
	if _, errs, err := f.git(imageWork, "push", f.sshURL("secretimg"), "main:refs/heads/main"); err != nil {
		t.Fatalf("push secretimg: %v\n%s", err, errs)
	}
	imageCommit := strings.TrimSpace(mustGit(t, imageWork, "rev-parse", "HEAD"))

	initial := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(initial, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	workflow := fmt.Sprintf(`version: 1
on:
  push:
jobs:
  local:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo local
  remote:
    image-file:
      repo: secretimg
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - run: echo remote
`, imageCommit)
	feature, head := f.cloneWithChange(t, map[string]string{".vole/workflows/ci.yaml": workflow}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	waitSpoolEmpty(t, f)

	// Move the base so the request needs a combined-result merge commit.
	moved, _ := f.cloneWithChange(t, map[string]string{"b.md": "base\n"}, "base move")
	if _, errs, err := f.git(moved, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("base move: %s", errs)
	}
	waitSpoolEmpty(t, f)

	// The request author owns the private source; combined-result resolution
	// must still ignore that identity and only read public sources.
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "keenan"),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}
	waitSpoolEmpty(t, f)

	// Loading the change page queues the combined result synchronously.
	_, cookie := f.browserSession(t, f.writerID)
	if resp, page := f.browserGet(t, "/"+f.repo+"/changes/"+reqID, cookie); resp.StatusCode != 200 {
		t.Fatalf("change page: status=%d body=%s", resp.StatusCode, page)
	}
	candidate := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return strings.HasPrefix(r.Ref, "refs/vole/candidates/")
	})
	if candidate.Job != "local" {
		t.Fatalf("first combined-result run = %+v, want local job", candidate)
	}
	list, err := f.srv.Runs.Recent(f.repo, 100)
	if err != nil {
		t.Fatal(err)
	}
	var candidateJobs []string
	for _, r := range list {
		if strings.HasPrefix(r.Ref, "refs/vole/candidates/") {
			candidateJobs = append(candidateJobs, r.Job)
		}
	}
	if len(candidateJobs) != 1 || candidateJobs[0] != "local" {
		t.Fatalf("combined-result jobs = %v, want only local", candidateJobs)
	}
}
