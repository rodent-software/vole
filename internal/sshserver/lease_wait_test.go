package sshserver

// A resident runner should cost the queue nothing while it is idle. These tests pin
// the two halves of that: a lease with a wait parks until work is queued, and a lease
// without one answers immediately. The wait is a hint — the lease still decides — so
// what is measured here is latency, not permission.

import (
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/id"
	"github.com/rodent-software/vole/internal/runs"
)

func (h *harness) enqueueJob(t *testing.T, jobName string) {
	t.Helper()
	runID, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.runs.Enqueue(runs.Run{
		ID:          runID,
		Repo:        h.repoName,
		Ref:         "refs/heads/main",
		Branch:      "main",
		SHA:         strings.Repeat("ab", 20),
		Workflow:    ".vole/workflows/ci.yaml",
		WorkflowSHA: strings.Repeat("cd", 20),
		Job:         jobName,
		Steps:       []runs.Step{{Name: "test", Run: "true"}},
		Created:     time.Now().UTC(),
	}, nil); err != nil {
		t.Fatal(err)
	}
}

// A connected runner is a row the page can show, and the row says what it is doing.
// Nothing else records that a runner exists, so this is the only proof it is visible.
func TestARunnerSessionIsVisibleWhileItIsConnected(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)
	if rep := c.call(runnerRequest{Op: "ping"}); rep.Error != "" {
		t.Fatal(rep.Error)
	}

	sessions, err := h.runs.Sessions(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("%d session(s) recorded for one connected runner", len(sessions))
	}
	if sessions[0].Account != h.writerID {
		t.Fatalf("the session is recorded for %q, want the account the key resolves to", sessions[0].Account)
	}
	if sessions[0].RunID != "" {
		t.Fatalf("an idle runner is recorded as building %q", sessions[0].RunID)
	}

	h.enqueueJob(t, "visible")
	lease := c.call(runnerRequest{Op: "lease"})
	if lease.Run == nil {
		t.Fatalf("no job was leased: %+v", lease)
	}
	sessions, err = h.runs.Sessions(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if sessions[0].RunID != lease.Run.ID || sessions[0].Repo != h.repoName {
		t.Fatalf("the session shows run %q in %q, want %q in %q",
			sessions[0].RunID, sessions[0].Repo, lease.Run.ID, h.repoName)
	}
}

// The reply to a parked lease arrives because a job was queued, not because the wait
// ran out: the wait is 30 seconds and the assertion is five, so a poll would fail it.
func TestALeaseWaitsForWorkInsteadOfPolling(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)
	if rep := c.call(runnerRequest{Op: "ping"}); rep.Error != "" {
		t.Fatal(rep.Error)
	}

	type result struct {
		rep runnerReply
		err error
	}
	got := make(chan result, 1)
	go func() {
		if err := c.enc.Encode(runnerRequest{Op: "lease", Wait: 30}); err != nil {
			got <- result{err: err}
			return
		}
		var rep runnerReply
		err := c.dec.Decode(&rep)
		got <- result{rep: rep, err: err}
	}()

	// Let the session park before queueing, so the wake-up is what answers it rather
	// than the initial lease attempt.
	time.Sleep(300 * time.Millisecond)
	h.enqueueJob(t, "waited")

	select {
	case r := <-got:
		if r.err != nil {
			t.Fatalf("reading the parked lease: %v", r.err)
		}
		if r.rep.Run == nil {
			t.Fatalf("the parked lease answered with no job: %+v", r.rep)
		}
		if r.rep.Run.Job != "waited" {
			t.Fatalf("leased %q, want the job that was queued", r.rep.Run.Job)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a lease parked for 30s did not return when a job was queued")
	}
}

// A one-shot runner is here for the job it was started for, so it must never park: an
// empty queue answers at once.
func TestALeaseWithoutAWaitAnswersAtOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)

	start := time.Now()
	rep := c.call(runnerRequest{Op: "lease"})
	if rep.Error != "" {
		t.Fatal(rep.Error)
	}
	if rep.Run != nil {
		t.Fatalf("leased %q from an empty queue", rep.Run.Job)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("a lease with no wait blocked for %s", waited)
	}
}
