package ssh

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
)

func TestArtifactInputsCannotCrossTrustNamespaces(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	now := time.Now().UTC()
	producerID, err := id.New(now)
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("ab", 20)
	producer := runs.Run{
		ID: producerID, Repo: h.repoName,
		Ref: "refs/heads/contrib/alice/fix", Branch: "contrib/alice/fix",
		SHA: sha, Workflow: ".vole/workflows/ci.yaml",
		WorkflowSHA: strings.Repeat("cd", 20), Job: "build",
		Steps: []runs.Step{{Name: "build", Run: "true"}}, Created: now,
	}
	if _, err := h.runs.Enqueue(producer, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := h.runs.Lease(runs.LeaseRequest{Owner: "writer", Repos: []string{h.repoName}, TTL: time.Minute}, now)
	if err != nil || leased == nil || leased.ID != producer.ID {
		t.Fatalf("lease = %+v, %v", leased, err)
	}
	oid := strings.Repeat("ef", 32)
	file := runs.Artifact{Name: "data.txt", OID: oid, Size: 3, Mode: 0o644}
	rec := runs.Record{
		RunID: leased.ID, Attempt: leased.Attempts, Repo: leased.Repo, Ref: leased.Ref,
		SHA: leased.SHA, Workflow: leased.Workflow, WorkflowSHA: leased.WorkflowSHA,
		Job: leased.Job, StepsSHA: leased.StepsSHA, Exit: 0, Finished: now, Signer: "writer",
		Steps:        []runs.StepResult{{Name: "build", Started: now, Finished: now.Add(time.Millisecond)}},
		Artifacts:    []runs.Artifact{file},
		ArtifactSets: []runs.ArtifactSet{{Name: "payload", Files: []runs.Artifact{file}}},
	}
	if ok, err := h.runs.RecordAttempt(leased.ID, "writer", rec, now); err != nil || !ok {
		t.Fatalf("record = %v, %v", ok, err)
	}

	newConsumer := func(ref, branch, job string) *runs.Run {
		t.Helper()
		cid, err := id.New(now)
		if err != nil {
			t.Fatal(err)
		}
		r := runs.Run{
			ID: cid, Repo: h.repoName, Ref: ref, Branch: branch, SHA: sha,
			Workflow: ".vole/workflows/ci.yaml", WorkflowSHA: strings.Repeat("cd", 20),
			Job: job, Steps: []runs.Step{{Name: "run", Run: "true"}}, Created: now,
			TriggerRunID: leased.ID,
			Inputs:       []runs.Input{{Artifact: "payload", From: "run", Path: "received/data.txt"}},
		}
		if _, err := h.runs.Enqueue(r, nil); err != nil {
			t.Fatal(err)
		}
		got, err := h.runs.Get(r.ID)
		if err != nil || got == nil {
			t.Fatal(err)
		}
		return got
	}

	trusted := newConsumer("refs/heads/main", "main", "publish")
	if inputs, reason := h.srv.resolveInputs(trusted); reason == "" || len(inputs) != 0 {
		t.Fatalf("a direct branch consumed a contributor artifact: inputs=%+v reason=%q", inputs, reason)
	} else if !strings.Contains(reason, "cross trust namespaces") {
		t.Fatalf("reason = %q, want trust refusal", reason)
	}

	untrusted := newConsumer("refs/heads/contrib/alice/fix", "contrib/alice/fix", "package")
	inputs, reason := h.srv.resolveInputs(untrusted)
	if reason != "" {
		t.Fatalf("same-trust input refused: %s", reason)
	}
	if len(inputs) != 1 || inputs[0].Artifact != "payload" || inputs[0].ProducerRun != leased.ID ||
		len(inputs[0].Files) != 1 || inputs[0].Files[0].OID != oid || inputs[0].Files[0].Mode != 0o644 {
		t.Fatalf("resolved input = %+v", inputs)
	}
	pins, err := h.runs.PinnedInputs(untrusted.ID)
	if err != nil || len(pins) != 1 || pins[0].ProducerRun != leased.ID || pins[0].Digest == "" {
		t.Fatalf("pins = %+v, %v", pins, err)
	}
}
