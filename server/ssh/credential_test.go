package ssh

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
)

// A job credential may use the Git transports for its own repository, including
// the LFS transfer session a normal Git push or pull starts. It must not reach a
// different repository or any other verb.
func TestRunCredentialUsesLFSOnlyForItsRepository(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	credKey, credPub := keypair(t, filepath.Join(h.dir, "credential"))
	credFP := fingerprint(t, credPub)
	now := time.Now().UTC()
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: credFP,
		Account:     "writer",
		Repo:        "demo",
		RunID:       "run-1",
		Expires:     now.Add(time.Hour),
	}, now); err != nil {
		t.Fatalf("set credential: %v", err)
	}

	// The allowed repository reaches the LFS handler: the capability
	// advertisement arrives instead of the credential refusal. Empty stdin ends the
	// session after the advertisement, which is enough to prove the gate opened.
	out, errs, code := runOverSSH(t, h, credKey, "git-lfs-transfer 'demo.git' download", "")
	if !strings.Contains(out, "version=1") {
		t.Fatalf("allowed LFS session did not advertise the protocol:\nstdout: %q\nstderr: %q\ncode: %d", out, errs, code)
	}
	if strings.Contains(errs, "job credential may only") {
		t.Fatalf("the run credential was refused an LFS session for its repository:\n%s", errs)
	}

	// The same credential cannot name another repository. Refusals are written on
	// the command's own output stream, which for git-lfs-transfer is stdout.
	out, errs, code = runOverSSH(t, h, credKey, "git-lfs-transfer 'other.git' download", "")
	if code == 0 || !strings.Contains(out+errs, `credential is for "demo"`) {
		t.Fatalf("a run credential reached another repository over LFS: code=%d stdout=%q stderr=%q", code, out, errs)
	}

	// Server verbs remain outside the run credential even when its account holds
	// an admin role. Minting a browser enrollment link is not a job capability.
	for _, command := range []string{"vole-run-list demo", "vole-passkey-enroll"} {
		out, errs, code = runOverSSH(t, h, credKey, command, "")
		if code == 0 || !strings.Contains(out+errs, "job credential may only") {
			t.Fatalf("a run credential reached server verb %q: code=%d stdout=%q stderr=%q", command, code, out, errs)
		}
	}
}

// A workflow-run consumer may read the log of the run that triggered it using its
// job credential, but not another run's log or another repository's.
func TestRunCredentialReadsOnlyItsTriggeringRunLog(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	runner := h.runner(t, h.keyPath)
	producer, job := h.leaseRun(t, runner, "build")

	const logText = "build failed: missing dependency\n"
	if _, err := h.logs.Append(h.repoName, producer.ID, 1, 0, []byte(logText)); err != nil {
		t.Fatalf("append log: %v", err)
	}
	rec := recordFor(job, h.writerID)
	rec.Exit = 1
	rec.LogSize = int64(len(logText))
	rec.Steps[0].Exit = 1
	rec.Steps[0].LogSize = int64(len(logText))
	if rep := runner.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec}); !rep.OK {
		t.Fatalf("finish producer: %+v", rep)
	}

	consumerID, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	consumer := runs.Run{
		ID: consumerID, Repo: h.repoName, Ref: "refs/heads/main", Branch: "main",
		SHA: strings.Repeat("ef", 20), Workflow: ".vole/workflows/repair.yaml",
		WorkflowSHA: strings.Repeat("12", 20), Job: "repair",
		Steps: []runs.Step{{Name: "repair", Run: "true"}}, Trigger: "workflow_run",
		TriggerAction: "failed", TriggerRunID: producer.ID, Created: time.Now().UTC(),
	}
	if _, err := h.runs.Enqueue(consumer, nil); err != nil {
		t.Fatal(err)
	}

	credKey, credPub := keypair(t, filepath.Join(h.dir, "run-credential"))
	now := time.Now().UTC()
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: fingerprint(t, credPub),
		Account:     "writer",
		Repo:        h.repoName,
		RunID:       consumerID,
		Expires:     now.Add(time.Hour),
	}, now); err != nil {
		t.Fatalf("set credential: %v", err)
	}

	out, errs, code := runOverSSH(t, h, credKey, "vole-run-log /demo.git "+producer.ID+" 0 0", "")
	if code != 0 || out != logText {
		t.Fatalf("triggering run log: code=%d stdout=%q stderr=%q", code, out, errs)
	}

	// The credential is for one trigger run, not the repository's other runs.
	out, errs, code = runOverSSH(t, h, credKey, "vole-run-log /demo.git "+consumerID+" 0 0", "")
	if code == 0 || !strings.Contains(errs, "only read the log of its triggering run") {
		t.Fatalf("credential read its own unrelated log: code=%d stdout=%q stderr=%q", code, out, errs)
	}

	// Nor may it name another repository.
	out, errs, code = runOverSSH(t, h, credKey, "vole-run-log /other.git "+producer.ID+" 0 0", "")
	if code == 0 || !strings.Contains(errs, `credential is for "demo"`) {
		t.Fatalf("credential named another repository: code=%d stdout=%q stderr=%q", code, out, errs)
	}
}
