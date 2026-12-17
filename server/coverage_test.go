package server_test

// Coverage reports, end to end: a job writes a report, the runner uploads it over
// SSH, the server parses it into the instance queue, and the run page, change
// request Files tab, CLI, and object-store sweep all read that one record.

import (
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/internal/coverage"
)

const coverageReport = `example.com/demo/pkg/a.go:1.1,1.5 1 1
example.com/demo/pkg/b.go:1.1,2.5 2 1
example.com/demo/pkg/b.go:3.1,3.5 1 0
`

func coverageWorkflow(report string) map[string]string {
	indented := strings.ReplaceAll(strings.TrimRight(report, "\n"), "\n", "\n          ")
	return map[string]string{
		"go.mod":   "module example.com/demo\n\ngo 1.26\n",
		"pkg/a.go": "package pkg\n\nfunc A() {}\n",
		".vole/workflows/ci.yaml": `version: 1
jobs:
  test:
    image: paca://forge.example.com/paca/images/alpine:3.22
    platform: linux
    architecture: amd64
    steps:
      - name: produce coverage
        run: |
          cat > coverage.out <<'REPORT'
          ` + indented + `
          REPORT
    coverage:
      path: coverage.out
      format: go-coverprofile
`,
	}
}

func TestWorkflowCoverageIsParsedAndShown(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)
	work := workRepo(t, coverageWorkflow(coverageReport))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)
	done := f.terminalRun(t)
	if done.Status != runs.StatusSuccess {
		t.Fatalf("run status = %s (exit %d)", done.Status, done.ExitCode)
	}
	cov, err := f.srv.Runs.Coverage(done.ID)
	if err != nil || cov == nil {
		t.Fatalf("Coverage = %+v, %v", cov, err)
	}
	if cov.Path != "coverage.out" || cov.Format != coverage.FormatGo ||
		cov.LinesTotal != 4 || cov.LinesCovered != 3 || cov.ParseError != "" {
		t.Fatalf("coverage = %+v", cov)
	}
	if len(cov.Files) != 2 || cov.Files[0].Path != "pkg/a.go" || cov.Files[1].Path != "pkg/b.go" {
		t.Fatalf("module paths were not mapped into the checkout: %+v", cov.Files)
	}

	code, page := f.get("/" + f.repo + "/runs/" + done.ID)
	if code != 200 {
		t.Fatalf("run page = %d", code)
	}
	for _, want := range []string{"Coverage", "75.0%", "3 of 4 lines", "pkg/a.go", "pkg/b.go", "/coverage"} {
		if !strings.Contains(page, want) {
			t.Fatalf("run page does not show %q:\n%s", want, page)
		}
	}
	downloadURL := f.http.URL + "/" + f.repo + "/runs/" + done.ID + "/coverage"
	resp, err := http.Get(downloadURL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != coverageReport {
		t.Fatalf("coverage download = %d %q", resp.StatusCode, body)
	}
	if got, want := resp.Header.Get("ETag"), `"`+cov.OID+`"`; got != want {
		t.Fatalf("ETag = %q, want %q", got, want)
	}

	out, errs, err := f.cli(work, "run", "show", done.ID, "--remote", f.sshURL(f.repo))
	if err != nil {
		t.Fatalf("run show: %v: %s", err, errs)
	}
	for _, want := range []string{"coverage:", "75.0%", "3/4 lines", coverage.FormatGo} {
		if !strings.Contains(out, want) {
			t.Fatalf("run show does not contain %q:\n%s", want, out)
		}
	}

	// A coverage report is not reachable from a git ref, so the sweep must keep it
	// through the queue's roots.
	oids, err := f.srv.Runs.CoverageOIDs()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := forge.GC(forge.GCOptions{
		Repos:   []forge.GCRepo{{Name: f.repo, Dir: filepath.Join(f.cfg.ReposDir(), f.repo+".git")}},
		Store:   f.srv.LFS,
		RunOIDs: oids,
		Now:     time.Now().Add(48 * time.Hour),
	}); err != nil {
		t.Fatalf("gc: %v", err)
	}
	if !f.srv.LFS.Has(f.repo, cov.OID) {
		t.Fatal("gc swept the coverage report")
	}

	// A change request touching pkg/b.go shows changed-line coverage on the added
	// lines, using the report attached to the head commit.
	feature, head := f.cloneWithChange(t, map[string]string{
		"pkg/b.go": "package pkg\n\nfunc B() {}\n",
	}, "add b")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.SHA == head })
	f.runOnce(t)
	f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.SHA == head && r.Status == runs.StatusSuccess
	})
	sess, cookie := f.browserSession(t, f.ownerID)
	resp, post := f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Add b"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, post)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")
	_, files := f.browserGet(t, "/"+f.repo+"/changes/"+id+"/files/pkg/b.go", cookie)
	for _, want := range []string{
		"Changed lines: 2/3 covered (66.7%)",
		"cov-covered", "cov-uncovered", "class=\"add cov-covered\"",
	} {
		if !strings.Contains(files, want) {
			t.Fatalf("change Files tab does not show %q:\n%s", want, files)
		}
	}
}

func TestMissingCoverageFailsTheRun(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)
	work := workRepo(t, workflowFile(`version: 1
jobs:
  test:
    image: paca://forge.example.com/paca/images/alpine:3.22
    platform: linux
    architecture: amd64
    steps:
      - run: echo no report
    coverage:
      path: coverage.out
      format: lcov
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)
	done := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if done.Status != runs.StatusFailed {
		t.Fatalf("run status = %s, want failed", done.Status)
	}
	_, log := f.get("/" + f.repo + "/runs/" + done.ID + "/log")
	if !strings.Contains(log, "coverage report") || !strings.Contains(log, "was not produced") {
		t.Fatalf("the log does not name the missing report:\n%s", log)
	}
}

func TestMalformedCoverageKeepsTheRunResult(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)
	work := workRepo(t, coverageWorkflow("not a Go profile\n"))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)
	done := f.terminalRun(t)
	if done.Status != runs.StatusSuccess {
		t.Fatalf("run status = %s (exit %d)", done.Status, done.ExitCode)
	}
	cov, err := f.srv.Runs.Coverage(done.ID)
	if err != nil || cov == nil || cov.ParseError == "" {
		t.Fatalf("coverage = %+v, %v; want a recorded parse error", cov, err)
	}
	code, page := f.get("/" + f.repo + "/runs/" + done.ID)
	if code != 200 || !strings.Contains(page, "could not be parsed") {
		t.Fatalf("run page does not mention the parse error (%d):\n%s", code, page)
	}
}
