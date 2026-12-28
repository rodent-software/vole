package runs

import (
	"testing"
	"time"

	voleid "rodent.software/vole/core/id"
)

func newRunID(t *testing.T, at time.Time) string {
	t.Helper()
	id, err := voleid.New(at)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestFailedJobRetriesWithPersistedBackoffThenFails(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	base := time.Unix(1_800_000_000, 0).UTC()
	r := run(newRunID(t, base), "demo", base)
	r.RetryMaxAttempts = 3
	r.RetryBackoff = 10 * time.Second
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}

	lease := func(at time.Time) *Run {
		t.Helper()
		got, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, at)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	fail := func(leased *Run, at time.Time) {
		t.Helper()
		if ok, err := s.RecordAttempt(leased.ID, "runner", recordFor(leased, "runner", 1, at), at); err != nil || !ok {
			t.Fatalf("RecordAttempt = %v, %v", ok, err)
		}
	}

	first := lease(base)
	if first == nil || first.Attempts != 1 {
		t.Fatalf("first lease = %+v", first)
	}
	fail(first, base.Add(time.Second))
	got, err := s.Get(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusQueued || got.Attempts != 1 || !got.WaitingForRetry() {
		t.Fatalf("after first failure = %+v", got)
	}
	wantNext := base.Add(11 * time.Second)
	if !got.NextAttemptAt.Equal(wantNext) {
		t.Fatalf("next attempt = %s, want %s", got.NextAttemptAt, wantNext)
	}
	if pending, err := s.PendingDispatches(10); err != nil || len(pending) != 0 {
		t.Fatalf("an intermediate retry dispatched workflow-run triggers: %+v, %v", pending, err)
	}
	if again := lease(base.Add(5 * time.Second)); again != nil {
		t.Fatalf("leased a retry before its backoff: %+v", again)
	}
	if again := lease(wantNext); again == nil || again.Attempts != 2 {
		t.Fatalf("second lease at due time = %+v", again)
	} else {
		fail(again, wantNext.Add(time.Second))
	}
	got, _ = s.Get(r.ID)
	wantNext = base.Add(32 * time.Second) // failed at +12s, backoff doubled to 20s
	if got.Status != StatusQueued || got.Attempts != 2 || !got.NextAttemptAt.Equal(wantNext) {
		t.Fatalf("after second failure = %+v, want next %s", got, wantNext)
	}
	third := lease(wantNext)
	if third == nil || third.Attempts != 3 {
		t.Fatalf("third lease = %+v", third)
	}
	fail(third, wantNext.Add(time.Second))
	got, _ = s.Get(r.ID)
	if got.Status != StatusFailed || got.Attempts != 3 || !got.NextAttemptAt.IsZero() {
		t.Fatalf("after final failure = %+v", got)
	}
	pending, err := s.PendingDispatches(10)
	if err != nil || len(pending) != 1 || pending[0].Status != StatusFailed {
		t.Fatalf("final failure dispatch = %+v, %v", pending, err)
	}
	if again := lease(base.Add(time.Hour)); again != nil {
		t.Fatalf("failed run leased again: %+v", again)
	}
}

func TestSuccessfulRetryClearsFailureAndDispatchesOnce(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	base := time.Unix(1_800_001_000, 0).UTC()
	r := run(newRunID(t, base), "demo", base)
	r.RetryMaxAttempts = 2
	r.RetryBackoff = 5 * time.Second
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	first, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, base)
	if err != nil || first == nil {
		t.Fatalf("first lease: %+v, %v", first, err)
	}
	if ok, err := s.RecordAttempt(first.ID, "runner", recordFor(first, "runner", 1, base.Add(time.Second)), base.Add(time.Second)); err != nil || !ok {
		t.Fatalf("first RecordAttempt = %v, %v", ok, err)
	}
	got, _ := s.Get(r.ID)
	second, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, got.NextAttemptAt)
	if err != nil || second == nil || second.Attempts != 2 {
		t.Fatalf("second lease: %+v, %v", second, err)
	}
	at := got.NextAttemptAt.Add(time.Second)
	if ok, err := s.RecordAttempt(second.ID, "runner", recordFor(second, "runner", 0, at), at); err != nil || !ok {
		t.Fatalf("second RecordAttempt = %v, %v", ok, err)
	}
	got, _ = s.Get(r.ID)
	if got.Status != StatusSuccess || !got.NextAttemptAt.IsZero() || got.Failure != "" {
		t.Fatalf("after success = %+v", got)
	}
	pending, err := s.PendingDispatches(10)
	if err != nil || len(pending) != 1 || pending[0].Status != StatusSuccess {
		t.Fatalf("success dispatch = %+v, %v", pending, err)
	}
}

func TestCanceledRetryIsNotLeased(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	base := time.Unix(1_800_002_000, 0).UTC()
	r := run(newRunID(t, base), "demo", base)
	r.RetryMaxAttempts = 3
	r.RetryBackoff = 30 * time.Second
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, base)
	if err != nil || leased == nil {
		t.Fatalf("lease: %+v, %v", leased, err)
	}
	at := base.Add(time.Second)
	if ok, err := s.RecordAttempt(leased.ID, "runner", recordFor(leased, "runner", 1, at), at); err != nil || !ok {
		t.Fatalf("RecordAttempt = %v, %v", ok, err)
	}
	if ok, err := s.CancelQueued(r.ID, "demo", "maintainer", at.Add(time.Second)); err != nil || !ok {
		t.Fatalf("CancelQueued = %v, %v", ok, err)
	}
	got, _ := s.Get(r.ID)
	if got.Status != StatusCanceled || !got.NextAttemptAt.IsZero() {
		t.Fatalf("canceled retry = %+v", got)
	}
	if again, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, base.Add(time.Hour)); err != nil || again != nil {
		t.Fatalf("canceled retry was leased: %+v, %v", again, err)
	}
}

func TestRetryMaxAttemptsAlsoCapsLostRunnerRecovery(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	base := time.Unix(1_800_003_000, 0).UTC()
	r := run(newRunID(t, base), "demo", base)
	r.RetryMaxAttempts = 2
	r.RetryBackoff = 5 * time.Second
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	if leased, err := s.Lease(LeaseRequest{Owner: "runner-a", Repos: []string{"demo"}, TTL: time.Minute}, base); err != nil || leased == nil {
		t.Fatalf("first lease: %+v, %v", leased, err)
	}
	at := base.Add(2 * time.Minute)
	requeued, canceled, failed, err := s.RequeueExpired(at)
	if err != nil || requeued != 1 || canceled != 0 || failed != 0 {
		t.Fatalf("first expiry = %d/%d/%d, %v", requeued, canceled, failed, err)
	}
	if leased, err := s.Lease(LeaseRequest{Owner: "runner-b", Repos: []string{"demo"}, TTL: time.Minute}, at); err != nil || leased == nil || leased.Attempts != 2 {
		t.Fatalf("second lease: %+v, %v", leased, err)
	}
	requeued, canceled, failed, err = s.RequeueExpired(at.Add(2 * time.Minute))
	if err != nil || requeued != 0 || canceled != 0 || failed != 1 {
		t.Fatalf("second expiry = %d/%d/%d, %v", requeued, canceled, failed, err)
	}
	got, _ := s.Get(r.ID)
	if got.Status != StatusFailed || got.Attempts != 2 {
		t.Fatalf("exhausted lost runner = %+v", got)
	}
}

func TestRequeueExpiredReleasesDueRetry(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	base := time.Unix(1_800_004_000, 0).UTC()
	r := run(newRunID(t, base), "demo", base)
	r.RetryMaxAttempts = 3
	r.RetryBackoff = 5 * time.Second
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	first, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, base)
	if err != nil || first == nil {
		t.Fatalf("first lease: %+v, %v", first, err)
	}
	failedAt := base.Add(time.Second)
	if ok, err := s.RecordAttempt(first.ID, "runner", recordFor(first, "runner", 1, failedAt), failedAt); err != nil || !ok {
		t.Fatalf("RecordAttempt = %v, %v", ok, err)
	}
	got, _ := s.Get(r.ID)
	due := got.NextAttemptAt
	requeued, canceled, failed, err := s.RequeueExpired(due)
	if err != nil || requeued != 0 || canceled != 0 || failed != 0 {
		t.Fatalf("sweep at due time = %d/%d/%d, %v", requeued, canceled, failed, err)
	}
	got, _ = s.Get(r.ID)
	if !got.NextAttemptAt.IsZero() || got.Status != StatusQueued {
		t.Fatalf("due retry was not released: %+v", got)
	}
	if second, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, due); err != nil || second == nil || second.Attempts != 2 {
		t.Fatalf("second lease = %+v, %v", second, err)
	}
}
