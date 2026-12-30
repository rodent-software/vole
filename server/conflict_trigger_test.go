package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/metadata"
)

// A conflicting change request queues one conflicted event for each base/head pair
// instead of repeating on every reconciliation tick.
func TestReconcileQueuesConflictTriggerOncePerBaseHead(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	const workflow = `version: 1
on:
  change-request:
    types: [conflicted]
jobs:
  fix:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo fix
`
	mainTip := h.commit(t, "refs/heads/main", workflow)
	if err := h.repo.Git().UpdateRef("refs/heads/feature", mainTip); err != nil {
		t.Fatal(err)
	}
	head := h.commitFiles(t, "refs/heads/feature", map[string]string{"README.md": "feature\n"})
	h.commitFiles(t, "refs/heads/main", map[string]string{"README.md": "base\n"})

	req, err := metadata.NewRequest("Conflict", "body", "rodent-coder", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "feature"
	if err := metadata.CreateRequest(h.repo.Git(), req, "rodent-coder"); err != nil {
		t.Fatalf("create request: %v", err)
	}

	h.s.reconcileCandidates()
	list, err := h.runs.Recent("demo", 50)
	if err != nil {
		t.Fatal(err)
	}
	var conflicted []*runs.Run
	for _, r := range list {
		if r.Trigger == "change_request" && r.TriggerAction == "conflicted" {
			conflicted = append(conflicted, r)
		}
	}
	if len(conflicted) != 1 {
		t.Fatalf("conflicted runs = %d, want 1", len(conflicted))
	}
	if conflicted[0].Branch != "main" || conflicted[0].Subject != req.ID {
		t.Fatalf("conflicted run branch/subject = %q/%q", conflicted[0].Branch, conflicted[0].Subject)
	}
	var payload struct {
		Action    string   `json:"action"`
		Sender    string   `json:"sender"`
		Conflicts []string `json:"conflicts"`
		Change    struct {
			ID string `json:"id"`
		} `json:"change_request"`
	}
	if err := json.Unmarshal([]byte(conflicted[0].EventPayload), &payload); err != nil {
		t.Fatalf("payload: %v\n%s", err, conflicted[0].EventPayload)
	}
	if payload.Action != "conflicted" || payload.Sender != "rodent-coder" || payload.Change.ID != req.ID {
		t.Fatalf("payload = %+v", payload)
	}
	if len(payload.Conflicts) != 1 || payload.Conflicts[0] != "README.md" {
		t.Fatalf("conflict paths = %v, want [README.md]", payload.Conflicts)
	}

	// The same base/head pair must not queue the same conflict again on the next tick.
	h.s.reconcileCandidates()
	list, err = h.runs.Recent("demo", 50)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, r := range list {
		if r.Trigger == "change_request" && r.TriggerAction == "conflicted" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("conflicted runs after second tick = %d, want 1", count)
	}

	// Moving the base to another conflicting tip is a new pair and queues a fresh event.
	h.commitFiles(t, "refs/heads/main", map[string]string{"README.md": "base again\n"})
	h.s.reconcileCandidates()
	list, err = h.runs.Recent("demo", 50)
	if err != nil {
		t.Fatal(err)
	}
	count = 0
	for _, r := range list {
		if r.Trigger == "change_request" && r.TriggerAction == "conflicted" &&
			strings.Contains(r.EventPayload, `"action":"conflicted"`) {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("conflicted runs after base move = %d, want 2", count)
	}
}

// Restarting the server must not re-emit a conflict for a base/head pair that an
// earlier process already queued: the deterministic pair occurrence is in the
// durable queue even though the in-memory cache is empty.
func TestReconcileDoesNotRepeatConflictEventAfterRestart(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	const workflow = `version: 1
on:
  change-request:
    types: [conflicted]
jobs:
  fix:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo fix
`
	mainTip := h.commit(t, "refs/heads/main", workflow)
	if err := h.repo.Git().UpdateRef("refs/heads/feature", mainTip); err != nil {
		t.Fatal(err)
	}
	head := h.commitFiles(t, "refs/heads/feature", map[string]string{"README.md": "feature\n"})
	h.commitFiles(t, "refs/heads/main", map[string]string{"README.md": "base\n"})

	req, err := metadata.NewRequest("Conflict", "body", "rodent-coder", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "feature"
	if err := metadata.CreateRequest(h.repo.Git(), req, "rodent-coder"); err != nil {
		t.Fatalf("create request: %v", err)
	}
	conflictedRuns := func() []*runs.Run {
		t.Helper()
		list, err := h.runs.Recent("demo", 50)
		if err != nil {
			t.Fatal(err)
		}
		var out []*runs.Run
		for _, r := range list {
			if r.Trigger == "change_request" && r.TriggerAction == "conflicted" {
				out = append(out, r)
			}
		}
		return out
	}

	h.s.reconcileCandidates()
	if got := len(conflictedRuns()); got != 1 {
		t.Fatalf("conflicted runs = %d, want 1", got)
	}

	if err := h.runs.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := runs.Open(filepath.Join(h.dir, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h.runs = st
	h.s = &Server{Repos: h.s.Repos, Runs: st, Log: h.s.Log}

	h.s.reconcileCandidates()
	got := conflictedRuns()
	if len(got) != 1 {
		t.Fatalf("conflicted runs after restart = %d, want 1", len(got))
	}
	if got[0].Status != runs.StatusQueued {
		t.Fatalf("conflicted run status after restart = %q, want queued", got[0].Status)
	}

	// A base move is a new base/head pair, so it still queues a fresh event after
	// the restart rather than being suppressed by the durable occurrence.
	h.commitFiles(t, "refs/heads/main", map[string]string{"README.md": "base again\n"})
	h.s.reconcileCandidates()
	if got := len(conflictedRuns()); got != 2 {
		t.Fatalf("conflicted runs after base move = %d, want 2", got)
	}
}
