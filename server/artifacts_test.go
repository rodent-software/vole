package server_test

// Workflow artifacts, end to end: a push declares outputs, a real runner expands
// the patterns in its checkout, uploads the bytes over SSH, and reports them with
// the result. The run page and the download are then read-only, like everything
// else on the web.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
)

func artifactWorkflow() map[string]string {
	return workflowFile(`version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: build two files
        run: mkdir -p dist && printf 'binary bytes\n' > dist/tool-linux && printf 'notes\n' > dist/NOTES.txt
    artifacts:
      - path: dist/*
`)
}

func TestWorkflowArtifactsArePublished(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	work := workRepo(t, artifactWorkflow())
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)

	done := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool { return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning })
	if done.Status != runs.StatusSuccess {
		t.Fatalf("run status = %s (exit %d)", done.Status, done.ExitCode)
	}
	arts, err := f.srv.Runs.Artifacts(done.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 2 || arts[0].Name != "NOTES.txt" || arts[1].Name != "tool-linux" {
		t.Fatalf("published %+v, want the two files from dist/", arts)
	}

	// The run page names them, so a download has a description of its build.
	code, page := f.get("/" + f.repo + "/runs/" + done.ID)
	if code != 200 {
		t.Fatalf("run page = %d", code)
	}
	for _, want := range []string{"tool-linux", "NOTES.txt", "download", done.Job} {
		if !strings.Contains(page, want) {
			t.Fatalf("run page does not show %q:\n%s", want, page)
		}
	}

	// The bytes come back out of the store, with the object id as the validator.
	url := f.http.URL + "/" + f.repo + "/runs/" + done.ID + "/artifacts/tool-linux"
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "binary bytes\n" {
		t.Fatalf("artifact download = %d %q", resp.StatusCode, body)
	}
	if got, want := resp.Header.Get("ETag"), `"`+arts[1].OID+`"`; got != want {
		t.Fatalf("ETag = %q, want %q", got, want)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("If-None-Match", `"`+arts[1].OID+`"`)
	again, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	again.Body.Close()
	if again.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional artifact request = %d, want 304", again.StatusCode)
	}

	if code, _ := f.get("/" + f.repo + "/runs/" + done.ID + "/artifacts/nope"); code != 404 {
		t.Fatalf("unknown artifact = %d, want 404", code)
	}
	// The repository page links the run, so the artifacts are reachable by clicking.
	if _, repoPage := f.get("/" + f.repo); !strings.Contains(repoPage, "/runs/"+done.ID) {
		t.Fatalf("repository page does not link the run:\n%s", repoPage)
	}
}

func nestedArtifactWorkflow() map[string]string {
	return workflowFile(`version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: build a tree
        run: |
          mkdir -p dist/apt dist/yum/repodata
          printf 'Package: vole\n' > dist/apt/Packages
          printf '<repomd/>\n' > dist/yum/repodata/repomd.xml
    artifacts:
      - path: dist/*/*
      - path: dist/*/*/*
`)
}

// A run output can be a tree too; the path is what the run page shows and what
// the download URL names, while the saved file keeps its base name.
func TestWorkflowArtifactTreeIsPublished(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	work := workRepo(t, nestedArtifactWorkflow())
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)

	done := f.terminalRun(t)
	arts, err := f.srv.Runs.Artifacts(done.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 2 || arts[0].Name != "apt/Packages" || arts[1].Name != "yum/repodata/repomd.xml" {
		t.Fatalf("published %+v, want the two nested paths", arts)
	}

	code, page := f.get("/" + f.repo + "/runs/" + done.ID)
	if code != 200 {
		t.Fatalf("run page = %d", code)
	}
	for _, want := range []string{"apt/Packages", "yum/repodata/repomd.xml"} {
		if !strings.Contains(page, want) {
			t.Fatalf("run page does not show %q:\n%s", want, page)
		}
	}

	for path, want := range map[string]string{
		"apt/Packages":            "Package: vole\n",
		"yum/repodata/repomd.xml": "<repomd/>\n",
	} {
		url := f.http.URL + "/" + f.repo + "/runs/" + done.ID + "/artifacts/" + path
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || string(body) != want {
			t.Fatalf("%s download = %d %q", path, resp.StatusCode, body)
		}
		if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="`+filepath.Base(path)+`"`) {
			t.Fatalf("%s Content-Disposition = %q", path, cd)
		}
	}
}

// TestRunArtifactsSurviveTheSweep pins the reachability rule: nothing in git names
// a build output, so the run queue is the only thing keeping it.
func TestRunArtifactsSurviveTheSweep(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)
	work := workRepo(t, artifactWorkflow())
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)
	done := f.terminalRun(t)
	arts, err := f.srv.Runs.Artifacts(done.ID)
	if err != nil || len(arts) == 0 {
		t.Fatalf("no artifacts to protect: %+v %v", arts, err)
	}

	oids, err := f.srv.Runs.ArtifactOIDs()
	if err != nil {
		t.Fatal(err)
	}
	res, err := forge.GC(forge.GCOptions{
		Repos:   []forge.GCRepo{{Name: f.repo, Dir: filepath.Join(f.cfg.ReposDir(), f.repo+".git")}},
		Store:   f.srv.LFS,
		RunOIDs: oids,
		Now:     time.Now().Add(48 * time.Hour), // past every grace period
	})
	if err != nil {
		t.Fatalf("gc: %v", err)
	}
	for _, a := range arts {
		if !f.srv.LFS.Has(f.repo, a.OID) {
			t.Fatalf("gc swept run artifact %q (%+v)", a.Name, res)
		}
	}
}

func TestRunArtifactsArePrivateForPrivateRepos(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	// Deliberately not published: an anonymous reader may not see it exists.
	work := workRepo(t, artifactWorkflow())
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)
	done := f.terminalRun(t)

	for _, path := range []string{
		"/" + f.repo + "/runs/" + done.ID,
		"/" + f.repo + "/runs/" + done.ID + "/artifacts/tool-linux",
	} {
		if code, _ := f.get(path); code != 404 {
			t.Fatalf("%s on a private repo = %d, want 404", path, code)
		}
	}

	// An authorized reader may fetch the page and the bytes; a shared cache must
	// not keep either and serve it to an anonymous reader.
	_, cookie := f.browserSession(t, f.ownerID)
	for _, path := range []string{
		"/" + f.repo + "/runs/" + done.ID,
		"/" + f.repo + "/runs/" + done.ID + "/artifacts/tool-linux",
	} {
		resp, _ := f.browserGet(t, path, cookie)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d, want 200 for the owner", path, resp.StatusCode)
		}
		if cc := resp.Header.Get("Cache-Control"); strings.Contains(cc, "public") {
			t.Fatalf("%s: Cache-Control = %q on a private repository", path, cc)
		}
	}
}

// Artifact uploads use the same runner role as the site and the checks. A bot
// with read access cannot upload; the role is what authorizes the object-store
// write.
func TestWorkflowArtifactsArePublishedByTheRunnerRole(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)
	key := f.addBot(t, "ci-runner", access.Runner)

	work := workRepo(t, artifactWorkflow())
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnceAs(t, key)
	done := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if done.Status != runs.StatusSuccess {
		t.Fatalf("run status = %s (exit %d)", done.Status, done.ExitCode)
	}
	arts, err := f.srv.Runs.Artifacts(done.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 2 {
		t.Fatalf("published %+v, want the two files from dist/", arts)
	}
}

// Artifact handoff inside one workflow: build publishes a named, executable
// artifact; the dependent job waits for it, receives it at the declared path with
// its mode intact, and publishes a second artifact.
func TestWorkflowArtifactHandoffWithinWorkflow(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	work := workRepo(t, workflowFile(`version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: build tool
        run: |
          mkdir -p dist
          printf '#!/bin/sh\necho artifact-ok\n' > dist/tool
          chmod 0755 dist/tool
    artifacts:
      - name: binary
        path: dist/tool
  package:
    needs: [build]
    image-file: verify
    guest: linux-amd64
    inputs:
      - artifact: binary
        from: build
        path: tools/tool
    steps:
      - name: run handed-off tool
        run: |
          test -x tools/tool
          tools/tool > packaged.txt
    artifacts:
      - name: packaged
        path: packaged.txt
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	build := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Job == "build" && r.Status == runs.StatusQueued
	})
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Job == "package" && r.Status == runs.StatusQueued
	})
	f.runOnce(t)
	buildDone := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.ID == build.ID && r.Status == runs.StatusSuccess
	})
	set, err := f.srv.Runs.LatestArtifactSet(f.repo, buildDone.ID, "binary")
	if err != nil || set == nil {
		t.Fatalf("build artifact set = %+v, %v", set, err)
	}
	if len(set.Files) != 1 || set.Files[0].Name != "tool" || set.Files[0].Mode&0o111 == 0 {
		t.Fatalf("build artifact set files = %+v", set.Files)
	}

	f.runOnce(t)
	pkg := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Job == "package" && r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if pkg.Status != runs.StatusSuccess {
		attempt, _ := f.srv.Runs.NewestAttempt(pkg.ID)
		b, _ := os.ReadFile(filepath.Join(f.cfg.LogsDir(), f.repo, pkg.ID, fmt.Sprintf("%d.log", pkg.Attempts)))
		t.Fatalf("package status = %s failure=%q message=%q attempt=%+v\nlog:\n%s", pkg.Status, pkg.Failure, pkg.FailureMessage, attempt, b)
	}
	pins, err := f.srv.Runs.PinnedInputs(pkg.ID)
	if err != nil || len(pins) != 1 {
		t.Fatalf("pins = %+v, %v", pins, err)
	}
	if pins[0].Artifact != "binary" || pins[0].ProducerRun != buildDone.ID ||
		pins[0].ProducerAttempt != set.Attempt || pins[0].Digest != set.Digest {
		t.Fatalf("pin = %+v, want build %s set %+v", pins[0], buildDone.ID, set)
	}

	arts, err := f.srv.Runs.Artifacts(pkg.ID)
	if err != nil || len(arts) != 1 || arts[0].Name != "packaged.txt" {
		t.Fatalf("package artifacts = %+v, %v", arts, err)
	}
	resp, err := http.Get(f.http.URL + "/" + f.repo + "/runs/" + pkg.ID + "/artifacts/packaged.txt")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "artifact-ok\n" {
		t.Fatalf("packaged output = %d %q", resp.StatusCode, body)
	}
	code, page := f.get("/" + f.repo + "/runs/" + pkg.ID)
	if code != 200 {
		t.Fatalf("package run page = %d", code)
	}
	for _, want := range []string{"Inputs", "binary", "tools/tool", buildDone.ID, set.Digest[:8]} {
		if !strings.Contains(page, want) {
			t.Fatalf("package run page does not show %q:\n%s", want, page)
		}
	}
}

// A workflow-run trigger hands the successful producer's named artifact to a
// second workflow at the same commit. The consumer's from:run input resolves to
// the exact producer run and pins it.
func TestWorkflowRunTriggerHandsOffArtifact(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"expected.txt": "from build\n",
		".vole/workflows/build.yaml": `version: 1
on:
  push:
    branches: [main]
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: |
          mkdir -p out
          printf 'from build\n' > out/data.txt
    artifacts:
      - name: payload
        path: out/data.txt
`,
		".vole/workflows/publish.yaml": `version: 1
on:
  workflow-run:
    workflows: [build]
    jobs: [build]
    types: [succeeded]
jobs:
  publish:
    image-file: verify
    guest: linux-amd64
    inputs:
      - artifact: payload
        from: run
        path: received/data.txt
    steps:
      - run: |
          cmp received/data.txt expected.txt
          printf 'published\n' > result.txt
    artifacts:
      - name: result
        path: result.txt
`,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	build := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Job == "build" && r.Status == runs.StatusQueued
	})
	f.runOnce(t)
	buildDone := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.ID == build.ID && r.Status == runs.StatusSuccess
	})
	publish := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Job == "publish" && r.Trigger == "workflow_run"
	})
	if publish.TriggerRunID != buildDone.ID || publish.SHA != buildDone.SHA || publish.TriggerAction != "succeeded" {
		t.Fatalf("triggered publish run = %+v", publish)
	}
	if !strings.Contains(publish.EventPayload, `"run_id":"`+buildDone.ID+`"`) {
		t.Fatalf("publish event payload = %s", publish.EventPayload)
	}
	f.runOnce(t)
	publishDone := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.ID == publish.ID && r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if publishDone.Status != runs.StatusSuccess {
		attempt, _ := f.srv.Runs.NewestAttempt(publishDone.ID)
		t.Fatalf("publish status = %s failure=%q message=%q attempt=%+v", publishDone.Status, publishDone.Failure, publishDone.FailureMessage, attempt)
	}
	set, err := f.srv.Runs.LatestArtifactSet(f.repo, buildDone.ID, "payload")
	if err != nil || set == nil {
		t.Fatalf("producer set = %+v, %v", set, err)
	}
	pins, err := f.srv.Runs.PinnedInputs(publishDone.ID)
	if err != nil || len(pins) != 1 || pins[0].ProducerRun != buildDone.ID || pins[0].Digest != set.Digest {
		t.Fatalf("pins = %+v, %v; want producer %s", pins, err, buildDone.ID)
	}
}
