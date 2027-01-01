package ssh

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
)

func storeRunArtifact(t *testing.T, h *harness, data string, mode uint32, name string) runs.Artifact {
	t.Helper()
	sum := sha256.Sum256([]byte(data))
	oid := hex.EncodeToString(sum[:])
	if _, _, err := h.objects.Put(h.repoName, oid, int64(len(data)), bytes.NewReader([]byte(data))); err != nil {
		t.Fatalf("store artifact %s: %v", name, err)
	}
	return runs.Artifact{Name: name, OID: oid, Size: int64(len(data)), Mode: mode}
}

// finishRunWithArtifacts leases one job, stores its objects, and finishes the
// attempt with the supplied flat artifacts and named sets.
func finishRunWithArtifacts(t *testing.T, h *harness, jobName string, artifacts []runs.Artifact, sets []runs.ArtifactSet) *runs.Run {
	t.Helper()
	c := h.runner(t, h.keyPath)
	run, job := h.leaseRun(t, c, jobName)
	rec := recordFor(job, h.writerID)
	rec.Artifacts = artifacts
	rec.ArtifactSets = sets
	if rep := c.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec}); !rep.OK {
		t.Fatalf("finish run: %+v", rep)
	}
	got, err := h.runs.Get(run.ID)
	if err != nil || got == nil {
		t.Fatalf("read finished run: %v", err)
	}
	return got
}

func TestRunArtifactsMetadataAndDownload(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	shot := storeRunArtifact(t, h, "png-bytes", 0o644, "desktop.png")
	manifest := storeRunArtifact(t, h, "manifest text", 0o644, "manifest.md")
	extra := storeRunArtifact(t, h, "extra report", 0o600, "reports/summary.txt")
	run := finishRunWithArtifacts(t, h, "ui", []runs.Artifact{shot, manifest, extra}, []runs.ArtifactSet{{
		Name: "ui-screenshots", Files: []runs.Artifact{shot, manifest},
	}})

	out, errs, code := runOverSSH(t, h, h.roKey, "vole-run-artifacts /demo.git "+run.ID, "")
	if code != 0 {
		t.Fatalf("artifacts list: code=%d stdout=%q stderr=%q", code, out, errs)
	}
	var entries []artifactJSON
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatalf("parse artifact metadata: %v\n%s", err, out)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want one named set and one flat artifact", entries)
	}
	var set *artifactJSON
	for i := range entries {
		if entries[i].ID == "ui-screenshots" {
			set = &entries[i]
		}
	}
	if set == nil || set.RunID != run.ID || set.Size != int64(len("png-bytes")+len("manifest text")) || len(set.Files) != 2 {
		t.Fatalf("named set entry = %+v", set)
	}
	if set.Files[0].Name != "desktop.png" || set.Files[0].ContentType != "image/png" ||
		set.Files[1].Name != "manifest.md" || set.Files[1].ContentType != "text/markdown" {
		t.Fatalf("named set files = %+v", set.Files)
	}
	if entries[1].ID != "reports/summary.txt" || entries[1].Files[0].ContentType != "text/plain" {
		t.Fatalf("flat entry = %+v", entries[1])
	}

	// Download the named set as a tar stream and check paths, modes, and bytes.
	tarOut, tarErrs, code := runOverSSH(t, h, h.roKey, "vole-run-artifact /demo.git "+run.ID+" ui-screenshots", "")
	if code != 0 {
		t.Fatalf("artifact download: code=%d stderr=%q", code, tarErrs)
	}
	tr := tar.NewReader(strings.NewReader(tarOut))
	got := map[string]string{}
	modes := map[string]int64{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		data, _ := io.ReadAll(tr)
		got[hdr.Name] = string(data)
		modes[hdr.Name] = hdr.Mode
	}
	if len(got) != 2 || got["desktop.png"] != "png-bytes" || got["manifest.md"] != "manifest text" {
		t.Fatalf("downloaded files = %+v", got)
	}
	if modes["desktop.png"] != 0o644 {
		t.Fatalf("downloaded mode = %#o", modes["desktop.png"])
	}

	// A flat output downloads by its published path too.
	flatOut, flatErrs, code := runOverSSH(t, h, h.roKey, "vole-run-artifact /demo.git "+run.ID+" reports/summary.txt", "")
	if code != 0 || !strings.Contains(flatOut, "extra report") {
		t.Fatalf("flat artifact download: code=%d stderr=%q stdout=%q", code, flatErrs, flatOut)
	}

	// Missing artifact is a clear refusal on stderr, never a partial archive.
	_, missErrs, code := runOverSSH(t, h, h.roKey, "vole-run-artifact /demo.git "+run.ID+" missing", "")
	if code == 0 || !strings.Contains(missErrs, `no artifact "missing"`) {
		t.Fatalf("missing artifact: code=%d stderr=%q", code, missErrs)
	}
}

func TestRunCredentialArtifactsAreScoped(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	shot := storeRunArtifact(t, h, "producer screenshot", 0o644, "shot.png")
	producer := finishRunWithArtifacts(t, h, "ui", []runs.Artifact{shot}, []runs.ArtifactSet{{
		Name: "ui-screenshots", Files: []runs.Artifact{shot},
	}})
	other := finishRunWithArtifacts(t, h, "other", nil, nil)
	normal := finishRunWithArtifactsOnSHA(t, h, strings.Repeat("cd", 20), "agent-normal")
	otherSame := finishRunWithArtifactsOnSHA(t, h, normal.SHA, "same-sha")

	consumerID, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	consumer := runs.Run{
		ID: consumerID, Repo: h.repoName, Ref: "refs/heads/main", Branch: "main",
		SHA: producer.SHA, Workflow: ".vole/workflows/ui-review.yaml",
		WorkflowSHA: strings.Repeat("12", 20), Job: "ui-review",
		Steps: []runs.Step{{Name: "ui-review", Run: "true"}}, Trigger: "workflow_run",
		TriggerAction: "succeeded", TriggerRunID: producer.ID, Created: time.Now().UTC(),
	}
	if _, err := h.runs.Enqueue(consumer, nil); err != nil {
		t.Fatal(err)
	}
	credKey, credPub := keypair(t, h.dir+"/run-credential")
	now := time.Now().UTC()
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: fingerprint(t, credPub), Account: "writer", Repo: h.repoName,
		RunID: consumerID, Expires: now.Add(time.Hour),
	}, now); err != nil {
		t.Fatal(err)
	}

	out, errs, code := runOverSSH(t, h, credKey, "vole-run-artifacts /demo.git "+producer.ID, "")
	if code != 0 || !strings.Contains(out, `"ui-screenshots"`) {
		t.Fatalf("triggering artifact metadata: code=%d stdout=%q stderr=%q", code, out, errs)
	}
	out, errs, code = runOverSSH(t, h, credKey, "vole-run-artifact /demo.git "+producer.ID+" ui-screenshots", "")
	if code != 0 || !strings.Contains(out, "producer screenshot") {
		t.Fatalf("triggering artifact download: code=%d stdout=%q stderr=%q", code, out, errs)
	}

	// The credential cannot read an unrelated run in the same repository.
	out, errs, code = runOverSSH(t, h, credKey, "vole-run-artifacts /demo.git "+other.ID, "")
	if code == 0 || !strings.Contains(out+errs, "only read artifacts of its triggering run") {
		t.Fatalf("unrelated run metadata: code=%d stdout=%q stderr=%q", code, out, errs)
	}
	// Another repository is refused before any lookup.
	out, errs, code = runOverSSH(t, h, credKey, "vole-run-artifacts /other.git "+producer.ID, "")
	if code == 0 || !strings.Contains(out+errs, `credential is for "demo"`) {
		t.Fatalf("other repository: code=%d stdout=%q stderr=%q", code, out, errs)
	}

	// A normal job credential may read artifacts for the commit it is processing
	// but not for an unrelated branch.
	normalKey, normalPub := keypair(t, h.dir+"/normal-credential")
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: fingerprint(t, normalPub), Account: "writer", Repo: h.repoName,
		RunID: normal.ID, Expires: now.Add(time.Hour),
	}, now); err != nil {
		t.Fatal(err)
	}
	out, errs, code = runOverSSH(t, h, normalKey, "vole-run-artifacts /demo.git "+producer.ID, "")
	if code == 0 {
		t.Fatalf("normal job credential read an unrelated commit: stdout=%q stderr=%q", out, errs)
	}
	// Same commit run is visible to the normal job credential.
	out, errs, code = runOverSSH(t, h, normalKey, "vole-run-artifacts /demo.git "+otherSame.ID, "")
	if code != 0 {
		t.Fatalf("normal job credential could not read same-commit run: code=%d stderr=%q stdout=%q", code, errs, out)
	}
}

func finishRunWithArtifactsOnSHA(t *testing.T, h *harness, sha, jobName string) *runs.Run {
	t.Helper()
	runID, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	run := runs.Run{
		ID: runID, Repo: h.repoName, Ref: "refs/heads/feature", Branch: "feature",
		SHA: sha, Workflow: ".vole/workflows/ci.yaml", WorkflowSHA: strings.Repeat("56", 20),
		Job: jobName, Steps: []runs.Step{{Name: "test", Run: "true"}}, Created: time.Now().UTC(),
	}
	if _, err := h.runs.Enqueue(run, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := h.runs.Lease(runs.LeaseRequest{Owner: "writer", Repos: []string{h.repoName}, TTL: time.Minute}, time.Now().UTC())
	if err != nil || leased == nil || leased.ID != runID {
		t.Fatalf("lease = %+v, %v", leased, err)
	}
	rec := runs.Record{
		RunID: leased.ID, Attempt: leased.Attempts, Repo: leased.Repo, Ref: leased.Ref,
		SHA: leased.SHA, Workflow: leased.Workflow, WorkflowSHA: leased.WorkflowSHA,
		Job: leased.Job, StepsSHA: leased.StepsSHA, Exit: 0, Finished: time.Now().UTC(),
		Signer: "writer",
		Steps:  []runs.StepResult{{Name: "test", Started: time.Now().UTC(), Finished: time.Now().UTC()}},
	}
	if ok, err := h.runs.RecordAttempt(leased.ID, "writer", rec, time.Now().UTC()); err != nil || !ok {
		t.Fatalf("record = %v, %v", ok, err)
	}
	got, err := h.runs.Get(runID)
	if err != nil || got == nil {
		t.Fatalf("get run: %v", err)
	}
	return got
}
