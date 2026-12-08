package server_test

// A site built by CI, end to end: the job declares a directory, the runner deploys
// it with the same snapshot code the pages CLI uses, and the site host serves the
// new tree. The stale case matters as much as the happy one — a snapshot deploy from
// an older commit would revert the site, so the runner refuses instead.

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
)

func pagesCIFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, func(c *config.Config) {
		c.LeaseSeconds = 5
		c.PagesDomain = pagesDomain
		c.PagesRef = "pages"
		c.PagesProcs = 2
		c.PagesCacheBytes = 1 << 20
	})
}

func siteWorkflow(headline string) map[string]string {
	return workflowFile(`version: 1
jobs:
  site:
    image: paca://forge.example.com/paca/images/alpine:3.22
    platform: linux
    architecture: amd64
    steps:
      - name: build the site
        run: mkdir -p site && printf '` + headline + `\n' > site/index.html
    pages:
      path: site
`)
}

// gatedSiteWorkflow is siteWorkflow with the build held until sentinel exists, so a
// test can land a second commit while the first build is still running. A run that is
// still queued when a newer tip arrives is now canceled outright (a superseded build
// is not started), so the staleness guard has to be exercised by a build that is
// already running — which is the case it is actually there for.
func gatedSiteWorkflow(headline, sentinel string) map[string]string {
	return workflowFile(`version: 1
jobs:
  site:
    image: paca://forge.example.com/paca/images/alpine:3.22
    platform: linux
    architecture: amd64
    steps:
      - name: build the site
        run: while [ ! -f ` + sentinel + ` ]; do sleep 0.1; done; mkdir -p site && printf '` + headline + `\n' > site/index.html
    pages:
      path: site
`)
}

func TestWorkflowDeploysTheSite(t *testing.T) {
	t.Parallel()
	f := pagesCIFixture(t)
	f.publish(f.repo)

	work := workRepo(t, siteWorkflow("<h1>built by CI</h1>"))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)
	done := f.terminalRun(t)

	// The site is live: the deploy is a push to the pages branch, so the existing
	// serving path needs to know nothing about CI.
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, body, _ := f.siteGet(f.repo+"."+pagesDomain, "/")
		if code == 200 && strings.Contains(body, "built by CI") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("site after the deploy = %d %q", code, body)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// The commit on the site branch names the run, so a clone (or the commit list)
	// says which build put that tree there.
	subject, _, _ := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"log", "-1", "--format=%s", "refs/heads/pages")
	if !strings.Contains(subject, done.ID) {
		t.Fatalf("site commit %q does not name run %s", subject, done.ID)
	}
	if !strings.Contains(subject, "site:") {
		t.Fatalf("site commit %q is not recognisable as a deploy", subject)
	}
	// The run log says what was published, so the job can be read after the fact.
	_, log := f.get("/" + f.repo + "/runs/" + done.ID + "/log")
	if !strings.Contains(log, "published 1 file(s) to pages") {
		t.Fatalf("run log does not mention the deploy:\n%s", log)
	}
}

// TestWorkflowRefusesAStaleSiteDeploy is the guard: a build that is already running
// when the branch moves must not publish, or the site would go backwards. The build is
// held on a sentinel so the tip moves while it is running. The move bypasses the push
// path on purpose: a push also asks a superseded running build to stop, and the guard
// is what covers the window before the runner sees that request.
func TestWorkflowRefusesAStaleSiteDeploy(t *testing.T) {
	t.Parallel()
	f := pagesCIFixture(t)
	f.publish(f.repo)

	sentinel := filepath.Join(t.TempDir(), "release")
	work := workRepo(t, gatedSiteWorkflow("<h1>first build</h1>", sentinel))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("first push: %s", errs)
	}
	first := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })

	// Lease the first run and hold it in its step, so the second commit lands while the
	// build is running rather than waiting.
	held := f.runnerCmd(t, "--once", "--dir", t.TempDir())
	held.Env = f.ciEnv()
	held.Stderr = io.Discard
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Process.Kill(); _ = held.Wait() })
	f.waitForRun(t, 15*time.Second, func(r *runs.Run) bool {
		return r.ID == first.ID && r.Status == runs.StatusRunning
	})

	// A second commit lands while the first build is still running, but it is not
	// pushed: the fetch moves the branch without going through the queue, so the
	// running build is not asked to stop and the deploy guard is what refuses it.
	if err := os.WriteFile(filepath.Join(work, "site-note.txt"), []byte("second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatal(errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "second commit"); err != nil {
		t.Fatal(errs)
	}
	bare := filepath.Join(f.cfg.ReposDir(), f.repo+".git")
	if _, errs, err := runGit(t, bare, "fetch", "-q", work, "refs/heads/main:refs/heads/main"); err != nil {
		t.Fatalf("move the tip: %s", errs)
	}

	// Let the held build finish; it is now building a commit that is no longer the tip.
	if err := os.WriteFile(sentinel, []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := f.waitForRun(t, 60*time.Second, func(r *runs.Run) bool {
		return r.ID == first.ID && (r.Status == runs.StatusFailed || r.Status == runs.StatusSuccess)
	})
	if stale.Status != runs.StatusFailed {
		t.Fatalf("the stale run ended %s, want failed", stale.Status)
	}
	_, log := f.get("/" + f.repo + "/runs/" + stale.ID + "/log")
	if !strings.Contains(log, "the site was not deployed") {
		t.Fatalf("stale run did not explain itself:\n%s", log)
	}
	if refs, _, _ := runGit(t, bare,
		"for-each-ref", "--format=%(refname)", "refs/heads/pages"); refs != "" {
		t.Fatalf("a stale build published a site: %q", refs)
	}

	// The newer run deploys normally, so the refusal is about staleness, not about CI
	// deploys being broken.
	if err := os.WriteFile(filepath.Join(work, "site-note-2.txt"), []byte("third\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatal(errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "third commit"); err != nil {
		t.Fatal(errs)
	}
	third, _, err := runGit(t, work, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("third push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.SHA == strings.TrimSpace(third) && r.Status == runs.StatusQueued
	})
	f.runOnce(t)
	fresh := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.SHA == strings.TrimSpace(third) && r.Status == runs.StatusSuccess
	})
	if fresh.ID == "" {
		t.Fatal("the newer run did not succeed")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, body, _ := f.siteGet(f.repo+"."+pagesDomain, "/")
		if code == 200 && strings.Contains(body, "first build") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("site after the fresh deploy = %d %q", code, body)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// A runner publishes the site with the documented role, not by being a
// maintainer. This is the end-to-end form of #282: the bot may clone, lease, and
// publish the site, and nothing else.
func TestWorkflowDeploysTheSiteAsTheRunnerRole(t *testing.T) {
	t.Parallel()
	f := pagesCIFixture(t)
	f.publish(f.repo)
	key := f.addBot(t, "ci-runner", access.Runner)

	work := workRepo(t, siteWorkflow("<h1>built by the runner role</h1>"))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnceAs(t, key)
	done := f.terminalRun(t)
	if done.Status != runs.StatusSuccess {
		t.Fatalf("run status = %s (exit %d), want success", done.Status, done.ExitCode)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		code, body, _ := f.siteGet(f.repo+"."+pagesDomain, "/")
		if code == 200 && strings.Contains(body, "built by the runner role") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("site after the deploy = %d %q", code, body)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
