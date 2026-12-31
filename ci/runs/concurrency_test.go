package runs

import (
	"testing"
	"time"
)

func TestConcurrencyQueueSerializesOnlyTheSameGroup(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	a := run(mustID(t), "demo", now)
	a.ConcurrencyGroup, a.ConcurrencyPolicy = "branch=main", "queue"
	b := run(mustID(t), "demo", now.Add(time.Second))
	b.Occurrence = "occ-b"
	b.ConcurrencyGroup, b.ConcurrencyPolicy = "branch=main", "queue"
	c := run(mustID(t), "demo", now.Add(2*time.Second))
	c.Occurrence = "occ-c"
	c.ConcurrencyGroup, c.ConcurrencyPolicy = "branch=other", "queue"
	for _, r := range []Run{a, b, c} {
		if created, err := s.Enqueue(r, nil); err != nil || !created {
			t.Fatalf("enqueue %s = %v, %v", r.Job, created, err)
		}
	}
	first, err := s.Lease(LeaseRequest{Owner: "r1", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || first == nil || first.ID != a.ID {
		t.Fatalf("first lease = %+v, %v; want %s", first, err, a.ID)
	}
	// A different group still runs while main is busy.
	second, err := s.Lease(LeaseRequest{Owner: "r2", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || second == nil || second.ID != c.ID {
		t.Fatalf("second lease = %+v, %v; want %s", second, err, c.ID)
	}
	if blocked, err := s.Lease(LeaseRequest{Owner: "r3", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || blocked != nil {
		t.Fatalf("same-group lease while running = %+v, %v; want nil", blocked, err)
	}
	if ok, err := s.Finish(first.ID, "r1", 0, now); err != nil || !ok {
		t.Fatalf("finish first = %v, %v", ok, err)
	}
	if ok, err := s.Finish(second.ID, "r2", 0, now); err != nil || !ok {
		t.Fatalf("finish second = %v, %v", ok, err)
	}
	next, err := s.Lease(LeaseRequest{Owner: "r3", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || next == nil || next.ID != b.ID {
		t.Fatalf("lease after release = %+v, %v; want %s", next, err, b.ID)
	}
}

func TestConcurrencyLatestSupersedesQueuedAndStopsRunning(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	old := run(mustID(t), "demo", now)
	old.Occurrence = "old"
	old.ConcurrencyGroup, old.ConcurrencyPolicy = "entity=issue-1", "latest"
	old.ConcurrencyCancelInProgress = true
	if _, err := s.Enqueue(old, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "r1", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil || leased.ID != old.ID {
		t.Fatalf("lease old = %+v, %v", leased, err)
	}
	newer := run(mustID(t), "demo", now.Add(time.Second))
	newer.Occurrence = "new"
	newer.ConcurrencyGroup, newer.ConcurrencyPolicy = "entity=issue-1", "latest"
	newer.ConcurrencyCancelInProgress = true
	if _, err := s.Enqueue(newer, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(old.ID)
	if err != nil || !got.CancelRequested || got.SupersededBy != newer.ID || got.CancelActor != "concurrency:"+newer.ID {
		t.Fatalf("old after supersede = %+v, %v", got, err)
	}
	held, cancelBy, err := s.Heartbeat(old.ID, "r1", time.Minute, now.Add(2*time.Second))
	if err != nil || !held || cancelBy != "concurrency:"+newer.ID {
		t.Fatalf("heartbeat = %v %q %v", held, cancelBy, err)
	}
	// The successor waits for the stopped running attempt to release its lease.
	if blocked, err := s.Lease(LeaseRequest{Owner: "r2", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || blocked != nil {
		t.Fatalf("successor leased while old running = %+v, %v", blocked, err)
	}
	if ok, err := s.Finish(old.ID, "r1", 1, now.Add(2*time.Second)); err != nil || !ok {
		t.Fatalf("finish old = %v, %v", ok, err)
	}
	finishedOld, err := s.Get(old.ID)
	if err != nil || finishedOld.Status != StatusCanceled {
		t.Fatalf("old after finish = %+v, %v", finishedOld, err)
	}
	next, err := s.Lease(LeaseRequest{Owner: "r2", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || next == nil || next.ID != newer.ID {
		t.Fatalf("lease successor = %+v, %v", next, err)
	}
}

func TestConcurrencyLatestRetiresQueuedRunsAndDependents(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	old := run(mustID(t), "demo", now)
	old.Job = "build"
	old.Occurrence = "old"
	old.ConcurrencyGroup, old.ConcurrencyPolicy = "deploy", "latest"
	if _, err := s.Enqueue(old, nil); err != nil {
		t.Fatal(err)
	}
	dependent := run(mustID(t), "demo", now.Add(100*time.Millisecond))
	dependent.Job = "package"
	dependent.Occurrence = "old"
	dependent.Needs = []string{"build"}
	if _, err := s.Enqueue(dependent, nil); err != nil {
		t.Fatal(err)
	}
	newer := run(mustID(t), "demo", now.Add(time.Second))
	newer.Job = "build"
	newer.Occurrence = "new"
	newer.ConcurrencyGroup, newer.ConcurrencyPolicy = "deploy", "latest"
	if _, err := s.Enqueue(newer, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(old.ID)
	if err != nil || got.Status != StatusCanceled || got.SupersededBy != newer.ID {
		t.Fatalf("old queued = %+v, %v", got, err)
	}
	dep, err := s.Get(dependent.ID)
	if err != nil || dep.Status != StatusCanceled || dep.CancelActor != "dependency:build" {
		t.Fatalf("dependent = %+v, %v", dep, err)
	}
	// Rerunning a superseded row clears the superseded marker and queues it again.
	if ok, err := s.Requeue(old.ID, "demo", now.Add(2*time.Second)); err != nil || !ok {
		t.Fatalf("requeue = %v, %v", ok, err)
	}
	got, err = s.Get(old.ID)
	if err != nil || got.Status != StatusQueued || got.SupersededBy != "" || got.CancelActor != "" {
		t.Fatalf("requeued old = %+v, %v", got, err)
	}
}

func TestConcurrencyLatestWithoutCancelInProgressWaitsForRunning(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	old := run(mustID(t), "demo", now)
	old.Occurrence = "old"
	old.ConcurrencyGroup, old.ConcurrencyPolicy = "g", "latest"
	if _, err := s.Enqueue(old, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "r1", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease old = %+v, %v", leased, err)
	}
	newer := run(mustID(t), "demo", now.Add(time.Second))
	newer.Occurrence = "new"
	newer.ConcurrencyGroup, newer.ConcurrencyPolicy = "g", "latest"
	if _, err := s.Enqueue(newer, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(old.ID)
	if err != nil || got.CancelRequested || got.SupersededBy != "" {
		t.Fatalf("old running was stopped without cancel-in-progress: %+v, %v", got, err)
	}
	if blocked, err := s.Lease(LeaseRequest{Owner: "r2", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || blocked != nil {
		t.Fatalf("successor leased while old running = %+v, %v", blocked, err)
	}
	if ok, err := s.Finish(old.ID, "r1", 0, now); err != nil || !ok {
		t.Fatalf("finish old = %v, %v", ok, err)
	}
	if next, err := s.Lease(LeaseRequest{Owner: "r2", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || next == nil || next.ID != newer.ID {
		t.Fatalf("lease successor = %+v, %v", next, err)
	}
}

func TestNonInterruptibleRunningJobIsNotStopped(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	old := run(mustID(t), "demo", now)
	old.Occurrence = "old"
	old.ConcurrencyGroup, old.ConcurrencyPolicy = "deploy", "latest"
	old.ConcurrencyCancelInProgress = true
	old.NonInterruptible = true
	if _, err := s.Enqueue(old, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "r1", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease old = %+v, %v", leased, err)
	}
	newer := run(mustID(t), "demo", now.Add(time.Second))
	newer.Occurrence = "new"
	newer.ConcurrencyGroup, newer.ConcurrencyPolicy = "deploy", "latest"
	newer.ConcurrencyCancelInProgress = true
	if _, err := s.Enqueue(newer, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(old.ID)
	if err != nil || got.CancelRequested || got.SupersededBy != "" {
		t.Fatalf("non-interruptible job was stopped: %+v, %v", got, err)
	}
	if ok, err := s.Finish(old.ID, "r1", 0, now); err != nil || !ok {
		t.Fatalf("finish old = %v, %v", ok, err)
	}
	if next, err := s.Lease(LeaseRequest{Owner: "r2", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || next == nil || next.ID != newer.ID {
		t.Fatalf("lease successor = %+v, %v", next, err)
	}
}

func TestConcurrencyLatestDoesNotCancelSiblingJobsInOneOccurrence(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	a := run(mustID(t), "demo", now)
	a.Job, a.Occurrence = "a", "occ-1"
	a.ConcurrencyGroup, a.ConcurrencyPolicy = "workflow=ci.yaml;branch=main", "latest"
	a.ConcurrencyScope, a.ConcurrencyCancelInProgress = "job", true
	b := run(mustID(t), "demo", now.Add(time.Millisecond))
	b.Job, b.Occurrence = "b", "occ-1"
	b.ConcurrencyGroup, b.ConcurrencyPolicy = a.ConcurrencyGroup, "latest"
	b.ConcurrencyScope, b.ConcurrencyCancelInProgress = "job", true
	if _, err := s.Enqueue(a, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue(b, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Run{a, b} {
		got, err := s.Get(r.ID)
		if err != nil || got.Status != StatusQueued || got.SupersededBy != "" {
			t.Fatalf("sibling %s = %+v, %v", r.Job, got, err)
		}
	}
	first, err := s.Lease(LeaseRequest{Owner: "r1", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || first == nil || (first.ID != a.ID && first.ID != b.ID) {
		t.Fatalf("first lease = %+v, %v", first, err)
	}
	if blocked, err := s.Lease(LeaseRequest{Owner: "r2", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || blocked != nil {
		t.Fatalf("sibling ran concurrently = %+v, %v", blocked, err)
	}
	otherID := a.ID
	if first.ID == a.ID {
		otherID = b.ID
	}
	if ok, err := s.Finish(first.ID, "r1", 0, now); err != nil || !ok {
		t.Fatalf("finish first = %v, %v", ok, err)
	}
	if next, err := s.Lease(LeaseRequest{Owner: "r2", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || next == nil || next.ID != otherID {
		t.Fatalf("lease sibling = %+v, %v; want %s", next, err, otherID)
	}
}

func TestWorkflowConcurrencyAllowsJobsInTheSameOccurrenceToRunTogether(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	a := run(mustID(t), "demo", now)
	a.Job, a.Occurrence = "a", "occ-1"
	a.ConcurrencyGroup, a.ConcurrencyPolicy, a.ConcurrencyScope = "branch=main", "latest", "workflow"
	b := run(mustID(t), "demo", now.Add(time.Millisecond))
	b.Job, b.Occurrence = "b", "occ-1"
	b.ConcurrencyGroup, b.ConcurrencyPolicy, b.ConcurrencyScope = a.ConcurrencyGroup, "latest", "workflow"
	next := run(mustID(t), "demo", now.Add(2*time.Millisecond))
	next.Job, next.Occurrence = "a", "occ-2"
	next.ConcurrencyGroup, next.ConcurrencyPolicy, next.ConcurrencyScope = a.ConcurrencyGroup, "latest", "workflow"
	for _, r := range []Run{a, b} {
		if _, err := s.Enqueue(r, nil); err != nil {
			t.Fatal(err)
		}
	}
	leasedA, err := s.Lease(LeaseRequest{Owner: "r1", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leasedA == nil || (leasedA.ID != a.ID && leasedA.ID != b.ID) {
		t.Fatalf("first lease = %+v, %v; want a job from occ-1", leasedA, err)
	}
	leasedB, err := s.Lease(LeaseRequest{Owner: "r2", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leasedB == nil || (leasedB.ID != a.ID && leasedB.ID != b.ID) || leasedB.ID == leasedA.ID {
		t.Fatalf("second lease = %+v, %v; want the other job from occ-1", leasedB, err)
	}
	if _, err := s.Enqueue(next, nil); err != nil {
		t.Fatal(err)
	}
	if blocked, err := s.Lease(LeaseRequest{Owner: "r3", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || blocked != nil {
		t.Fatalf("next occurrence leased while occ-1 running = %+v, %v", blocked, err)
	}
	for _, r := range []*Run{leasedA, leasedB} {
		if ok, err := s.Finish(r.ID, r.LeaseOwner, 0, now); err != nil || !ok {
			t.Fatalf("finish %s = %v, %v", r.ID, ok, err)
		}
	}
	if got, err := s.Lease(LeaseRequest{Owner: "r3", Repos: []string{"demo"}, TTL: time.Minute}, now); err != nil || got == nil || got.ID != next.ID {
		t.Fatalf("lease next occurrence = %+v, %v", got, err)
	}
}

func TestConcurrencyLatestDoesNotSupersedeAnotherActionOfTheSameEvent(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	first := run(mustID(t), "demo", now)
	first.Occurrence = "m1:issue:edited:01ISSUE"
	first.EventBatch = "m1:issue:01ISSUE"
	first.ConcurrencyGroup, first.ConcurrencyPolicy = "subject=01ISSUE;trigger=issue;workflow=.vole/workflows/ci.yaml", "latest"
	second := run(mustID(t), "demo", now.Add(time.Millisecond))
	second.Occurrence = "m1:issue:assigned:01ISSUE"
	second.EventBatch = first.EventBatch
	second.ConcurrencyGroup, second.ConcurrencyPolicy = first.ConcurrencyGroup, "latest"
	for _, r := range []Run{first, second} {
		if _, err := s.Enqueue(r, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []Run{first, second} {
		got, err := s.Get(r.ID)
		if err != nil || got.Status != StatusQueued || got.SupersededBy != "" {
			t.Fatalf("action %s = %+v, %v; want queued and not superseded", r.Occurrence, got, err)
		}
	}

	later := run(mustID(t), "demo", now.Add(time.Second))
	later.Occurrence = "m2:issue:edited:01ISSUE"
	later.EventBatch = "m2:issue:01ISSUE"
	later.ConcurrencyGroup, later.ConcurrencyPolicy = first.ConcurrencyGroup, "latest"
	if _, err := s.Enqueue(later, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Run{first, second} {
		got, err := s.Get(r.ID)
		if err != nil || got.Status != StatusCanceled || got.SupersededBy != later.ID {
			t.Fatalf("older action %s = %+v, %v; want canceled by %s", r.Occurrence, got, err, later.ID)
		}
	}
}
