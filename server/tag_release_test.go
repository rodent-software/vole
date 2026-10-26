package server_test

// A tag push is a release build: the workflow opts in with on.push.tags, the run
// carries the tag, and the run's release-flagged artifacts are committed as the
// tag's release artifacts — the same pointers `vole release attach` writes.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/forge/config"
)

func tagWorkflow() map[string]string {
	return workflowFile(`version: 1
on:
  push:
    tags: ['v*']
jobs:
  release:
    image: alpine:3.22
    env:
      RELEASE_KIND: tool
    steps:
      - name: build
        run: mkdir -p dist && printf 'release binary\n' > dist/tool-linux
    artifacts:
      - path: dist/*
        release: true
`)
}

func TestTagPushBuildsARelease(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	work := workRepo(t, tagWorkflow())
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	// A workflow that says "tags:" runs on tags: a branch push must not queue it, or
	// every commit would try to publish a release.
	time.Sleep(1500 * time.Millisecond) // one spool tick
	if list, _ := f.srv.Runs.Recent(f.repo, 10); len(list) != 0 {
		t.Fatalf("a branch push queued %d run(s) for a tag-only workflow", len(list))
	}

	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "first release\n"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}

	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	if queued.Tag != "v1.0.0" || !queued.TagAnnotated || queued.Branch != "" {
		t.Fatalf("queued run: tag=%q annotated=%v branch=%q", queued.Tag, queued.TagAnnotated, queued.Branch)
	}
	if queued.SHA == "" {
		t.Fatal("the run has no commit: a tag object is not something a runner can check out")
	}
	if len(queued.ReleaseArtifacts) != 1 || queued.ReleaseArtifacts[0] != "dist/*" {
		t.Fatalf("release artifacts = %v", queued.ReleaseArtifacts)
	}
	// The job's environment is pinned with everything else and travels with the lease.
	if queued.Env["RELEASE_KIND"] != "tool" {
		t.Fatalf("queued env = %v", queued.Env)
	}

	f.runOnce(t)
	done := f.terminalRun(t)

	// The release page is the proof: the runner committed the pointers, and the web
	// reads them exactly as it reads a person's `vole release attach`.
	code, page := f.get("/r/" + f.repo + "/releases/v1.0.0")
	if code != 200 {
		t.Fatalf("release page = %d", code)
	}
	if !strings.Contains(page, "tool-linux") {
		t.Fatalf("release page does not show the built artifact:\n%s", page)
	}
	code, body := f.get("/r/" + f.repo + "/releases/v1.0.0/artifacts/tool-linux")
	if code != 200 || body != "release binary\n" {
		t.Fatalf("artifact download = %d %q", code, body)
	}
	// The pointer commit names the run, so a clone says which build shipped the bytes.
	repoDir := filepath.Join(f.cfg.ReposDir(), f.repo+".git")
	subject, _, _ := runGit(t, repoDir, "log", "-1", "--format=%s", "refs/heads/vole")
	if !strings.Contains(subject, done.ID) {
		t.Fatalf("metadata commit %q does not name run %s", subject, done.ID)
	}
	// One commit carries both: the record and the release pointer are the same push, so
	// a release cannot name bytes whose build has no record, and a run costs one push
	// rather than one per output.
	tip, _, _ := runGit(t, repoDir, "ls-tree", "-r", "--name-only", "refs/heads/vole")
	for _, want := range []string{
		"runs/" + done.ID + "/1/record.md",
		"releases/v1.0.0/tool-linux",
	} {
		if !strings.Contains(tip, want) {
			t.Fatalf("the run's commit does not carry %s; it has:\n%s", want, tip)
		}
	}
	// And the run page shows the tag it built for.
	if _, runPage := f.get("/r/" + f.repo + "/runs/" + done.ID); !strings.Contains(runPage, "tag v1.0.0") {
		t.Fatalf("run page does not show the tag:\n%s", runPage)
	}
}

// TestTagPushRefusesALightweightTag: a lightweight tag has no notes and no tagger, so
// it cannot name a release. The build still runs — the failure is at the publish.
func TestTagPushRefusesALightweightTag(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)
	work := workRepo(t, tagWorkflow())
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "v2.0.0"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v2.0.0:refs/tags/v2.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	queued := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	if queued.TagAnnotated {
		t.Fatal("a lightweight tag was reported as annotated")
	}
	f.runOnce(t)
	failed := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusFailed })
	_, log := f.get("/r/" + f.repo + "/runs/" + failed.ID + "/log")
	if !strings.Contains(log, "lightweight tag") {
		t.Fatalf("the failure does not explain itself:\n%s", log)
	}
	// Nothing was published, so the release page has no artifacts.
	if _, page := f.get("/r/" + f.repo + "/releases/v2.0.0"); strings.Contains(page, "tool-linux") {
		t.Fatalf("a lightweight tag got release artifacts:\n%s", page)
	}
}
