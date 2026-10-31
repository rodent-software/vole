package runs

import (
	"strings"
	"testing"
	"time"

	voleid "github.com/rodent-software/vole/core/id"
)

func leasedRun(t *testing.T, s *Store, repo, owner string) *Run {
	t.Helper()
	now := time.Now().UTC()
	id, err := voleid.New(now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue(run(id, repo, now), nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: owner, Repos: []string{repo}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	return leased
}

func recordFor(r *Run, signer string, exit int, now time.Time) Record {
	return Record{
		RunID: r.ID, Attempt: r.Attempts, Repo: r.Repo, Ref: r.Ref, SHA: r.SHA,
		Workflow: r.Workflow, WorkflowSHA: r.WorkflowSHA, Job: r.Job,
		StepsSHA: r.StepsSHA, Exit: exit, Finished: now, Signer: signer,
		Steps: []StepResult{{
			Name: "build", Started: now, Finished: now.Add(time.Millisecond), Exit: exit,
		}},
	}
}

func TestRecordAttemptStoresOneAppendOnlyResult(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner")

	rec := recordFor(leased, "runner", 0, now)
	ok, err := s.RecordAttempt(leased.ID, "runner", rec, now)
	if err != nil || !ok {
		t.Fatalf("RecordAttempt = %v, %v", ok, err)
	}
	got, err := s.Get(leased.ID)
	if err != nil || got.Status != StatusSuccess || got.ExitCode != 0 {
		t.Fatalf("run = %+v, %v", got, err)
	}
	stored, err := s.Attempt(leased.ID, leased.Attempts)
	if err != nil || stored == nil {
		t.Fatalf("attempt = %+v, %v", stored, err)
	}
	if stored.Signer != "runner" || stored.SHA != leased.SHA || len(stored.Steps) != 1 ||
		stored.Steps[0].Duration() <= 0 {
		t.Fatalf("stored attempt = %+v", stored)
	}
	if att, err := s.Attestation(leased.ID); err != nil || att == nil || att.Signer != "runner" {
		t.Fatalf("attestation = %+v, %v", att, err)
	}

	// A retry after a lost reply is the same bytes and is accepted.
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err != nil || !ok {
		t.Fatalf("retry = %v, %v", ok, err)
	}

	// Different bytes for the same attempt are a rewrite of evidence, not a result.
	changed := rec
	changed.Exit = 1
	if ok, err := s.RecordAttempt(leased.ID, "runner", changed, now); err != nil || ok {
		t.Fatalf("a rewritten attempt was accepted: %v, %v", ok, err)
	}
	stored, err = s.Attempt(leased.ID, leased.Attempts)
	if err != nil || stored == nil || stored.Exit != 0 {
		t.Fatalf("the stored attempt changed: %+v, %v", stored, err)
	}
}

func TestRecordAttemptRefusesAnotherJob(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	leased := leasedRun(t, s, "demo", "runner")

	rec := recordFor(leased, "runner", 0, now)
	rec.SHA = strings.Repeat("ff", 20)
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err == nil || ok {
		t.Fatalf("a record for another commit was accepted: %v, %v", ok, err)
	}
	if got, _ := s.Get(leased.ID); got.Status != StatusRunning {
		t.Fatalf("a refused record changed the run: %+v", got)
	}
}

// A runner whose lease expires while its last step is still running may finish
// before anybody else leases the job. That result is the real one: storing it
// avoids a second attempt for work that already succeeded.
func TestRecordAttemptAcceptsALateFinishBeforeAnotherLease(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	leased := leasedRun(t, s, "demo", "runner-a")
	at := time.Now().UTC().Add(2 * time.Minute)
	if back, _, err := s.RequeueExpired(at); err != nil || back != 1 {
		t.Fatalf("requeued %d, err %v", back, err)
	}
	rec := recordFor(leased, "runner-a", 0, at)
	ok, err := s.RecordAttempt(leased.ID, "runner-a", rec, at)
	if err != nil || !ok {
		t.Fatalf("a late finish was refused: %v, %v", ok, err)
	}
	got, err := s.Get(leased.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusSuccess || got.Attempts != 1 {
		t.Fatalf("run = %+v, want a successful first attempt", got)
	}
	if stored, err := s.Attempt(leased.ID, 1); err != nil || stored == nil || stored.Exit != 0 {
		t.Fatalf("attempt = %+v, %v", stored, err)
	}
}

// The window closes when another runner leases the job: the old runner's attempt
// is no longer the run's current attempt, so its late record must not win.
func TestRecordAttemptRefusesALateFinishAfterAnotherLease(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	leased := leasedRun(t, s, "demo", "runner-a")
	at := time.Now().UTC().Add(2 * time.Minute)
	if _, _, err := s.RequeueExpired(at); err != nil {
		t.Fatal(err)
	}
	again, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: []string{"demo"}, TTL: time.Minute}, at)
	if err != nil || again == nil || again.Attempts != 2 {
		t.Fatalf("second lease = %+v, %v", again, err)
	}
	rec := recordFor(leased, "runner-a", 0, at)
	if ok, err := s.RecordAttempt(leased.ID, "runner-a", rec, at); err != nil || ok {
		t.Fatalf("a record for an overtaken attempt was accepted: %v, %v", ok, err)
	}
	got, _ := s.Get(leased.ID)
	if got.Status != StatusRunning || got.Attempts != 2 {
		t.Fatalf("run = %+v, want the second attempt still running", got)
	}
	if stored, _ := s.Attempt(leased.ID, 1); stored != nil {
		t.Fatalf("the overtaken attempt was stored: %+v", stored)
	}
}

// Only the runner that held the attempt may report it late. The owner stays on the
// queued row for exactly that reason.
func TestRecordAttemptRefusesALateFinishFromAStranger(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	leased := leasedRun(t, s, "demo", "runner-a")
	at := time.Now().UTC().Add(2 * time.Minute)
	if _, _, err := s.RequeueExpired(at); err != nil {
		t.Fatal(err)
	}
	rec := recordFor(leased, "runner-b", 0, at)
	if ok, err := s.RecordAttempt(leased.ID, "runner-b", rec, at); err != nil || ok {
		t.Fatalf("a stranger reported the waiting attempt: %v, %v", ok, err)
	}
	if got, _ := s.Get(leased.ID); got.Status != StatusQueued || got.Attempts != 1 {
		t.Fatalf("run = %+v, want the first attempt still queued", got)
	}
}
