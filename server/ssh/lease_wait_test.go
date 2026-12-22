package ssh

// A resident runner should cost the queue nothing while it is idle. These tests pin
// the two halves of that: a lease with a wait parks until work is queued, and a lease
// without one answers immediately. The wait is a hint — the lease still decides — so
// what is measured here is latency, not permission.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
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
	if sessions[0].Name != h.writerID {
		t.Fatalf("the session is recorded for %q, want the account the key resolves to", sessions[0].Name)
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

// A runner announces its capabilities with ping as well, so the admin page is right
// from the first connection rather than waiting for the first idle lease timeout.
func TestRunnerCapabilitiesAreRecordedWithPing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)
	rep := c.call(runnerRequest{
		Op: "ping", Repos: []string{"paca", "vole"}, Labels: []string{"gpu"},
		Guests: []string{"windows/amd64"}, Network: "bridge",
		Version: "0.2.0", Host: "rodent-2", HostPlatform: "windows/amd64",
	})
	if rep.Error != "" {
		t.Fatal(rep.Error)
	}
	sessions, err := h.runs.Sessions(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("%d session(s) recorded, want 1", len(sessions))
	}
	s := sessions[0]
	if got := strings.Join(s.Guests, ", "); got != "windows/amd64" {
		t.Fatalf("session guests = %q, want windows/amd64", got)
	}
	if got := strings.Join(s.Labels, ", "); got != "gpu" {
		t.Fatalf("session labels = %q, want gpu", got)
	}
	if got := strings.Join(s.RepoFilter, ", "); got != "paca, vole" {
		t.Fatalf("session repo filter = %q, want paca, vole", got)
	}
	if s.Network != "bridge" {
		t.Fatalf("session network = %q, want bridge", s.Network)
	}
	if s.Version != "0.2.0" || s.Host != "rodent-2" || s.HostPlatform != "windows/amd64" {
		t.Fatalf("session identity = %q on %q (%q)", s.Version, s.Host, s.HostPlatform)
	}
}

// A runner that takes a job immediately never pauses on an idle lease, so recording
// its capabilities only on the idle path left the page showing "any guest" and no
// network for the whole job. The lease request itself has to record them first.
func TestRunnerCapabilitiesAreRecordedWhenItLeasesImmediately(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.enqueueJob(t, "windows-or-linux")
	c := h.runner(t, h.keyPath)
	lease := c.call(runnerRequest{
		Op: "lease", Repos: []string{h.repoName}, Labels: []string{"gpu"},
		Guests: []string{"windows/amd64", "linux/amd64"}, Network: "bridge",
		Version: "0.2.0", Host: "rodent-2", HostPlatform: "windows/amd64",
	})
	if lease.Run == nil {
		t.Fatalf("no job was leased: %+v", lease)
	}
	sessions, err := h.runs.Sessions(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("%d session(s) recorded, want 1", len(sessions))
	}
	s := sessions[0]
	if got := strings.Join(s.Guests, ", "); got != "windows/amd64, linux/amd64" {
		t.Fatalf("session guests = %q, want both advertised pairs", got)
	}
	if got := strings.Join(s.Labels, ", "); got != "gpu" {
		t.Fatalf("session labels = %q, want gpu", got)
	}
	if got := strings.Join(s.RepoFilter, ", "); got != h.repoName {
		t.Fatalf("session repo filter = %q, want %s", got, h.repoName)
	}
	if s.Network != "bridge" {
		t.Fatalf("session network = %q, want bridge", s.Network)
	}
	if s.Version != "0.2.0" || s.Host != "rodent-2" || s.HostPlatform != "windows/amd64" {
		t.Fatalf("session identity = %q on %q (%q)", s.Version, s.Host, s.HostPlatform)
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

// A runner with --jobs N is N sessions, and the queue has to hand each one a
// different job: two sessions that lease the same run would run it twice and race
// each other to report it.
func TestSeveralSessionsLeaseDifferentJobs(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	const slots = 4
	// A distinct job name per run: enqueue is idempotent per (repo, ref, sha,
	// workflow, job), so four identical enqueues are one run.
	for i := 0; i < slots; i++ {
		h.enqueueJob(t, fmt.Sprintf("slot-%d", i))
	}

	seen := make(map[string]bool, slots)
	for i := 0; i < slots; i++ {
		c := h.runner(t, h.keyPath)
		rep := c.call(runnerRequest{Op: "lease"})
		if rep.Run == nil {
			t.Fatalf("slot %d leased nothing: %+v", i, rep)
		}
		if seen[rep.Run.ID] {
			t.Fatalf("two sessions leased the same run %s", rep.Run.ID)
		}
		seen[rep.Run.ID] = true
	}
	if len(seen) != slots {
		t.Fatalf("%d distinct runs leased across %d sessions", len(seen), slots)
	}

	// One job, one attempt: each session's lease is the attempt it reports under, and
	// they cannot share one.
	for id := range seen {
		run, err := h.runs.Get(id)
		if err != nil || run == nil {
			t.Fatalf("leased run %s is not in the queue: %v", id, err)
		}
		if run.Attempts != 1 {
			t.Fatalf("run %s is on attempt %d after one lease", id, run.Attempts)
		}
	}
}

// max_jobs_per_repo is what stops one repository's burst from taking every slot on
// the instance. A repository at its cap is skipped rather than blocking the lease.
func TestARepositoryAtItsCapLeavesTheSlotsForOthers(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, func(c *Config) { c.MaxJobsPerRepo = 2 })
	for i := 0; i < 3; i++ {
		h.enqueueJob(t, fmt.Sprintf("burst-%d", i))
	}

	leased := 0
	for i := 0; i < 3; i++ {
		c := h.runner(t, h.keyPath)
		if c.call(runnerRequest{Op: "lease"}).Run != nil {
			leased++
		}
	}
	if leased != 2 {
		t.Fatalf("%d job(s) leased from a repository capped at 2", leased)
	}
}
