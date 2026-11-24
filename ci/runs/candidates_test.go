package runs

import (
	"testing"
	"time"
)

// A combined result is a branch-check result even though its ref is not a branch:
// it is the tree a landing writes, and the gate asks for it by commit.
func TestForSHAIncludesCombinedResultsAndStillExcludesTags(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	candidateSHA := "cccccccccccccccccccccccccccccccccccccccc"

	candidate := run("1", "demo", now)
	candidate.Ref = "refs/vole/candidates/REQ/main-" + candidateSHA
	candidate.Branch = "main"
	candidate.SHA = candidateSHA

	tag := run("2", "demo", now)
	tag.Ref = "refs/tags/v1.0.0"
	tag.Branch = ""
	tag.Tag = "v1.0.0"
	tag.SHA = candidateSHA

	for _, r := range []Run{candidate, tag} {
		if _, err := s.Enqueue(r, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ForSHA("demo", candidateSHA)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[Key(candidate.Workflow, candidate.Job)].ID != candidate.ID {
		t.Fatalf("ForSHA = %+v, want the combined-result run only", got)
	}
}

func TestAutoMergeRoundTrip(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	if err := s.ArmAutoMerge("demo", "REQ", "keenan", now); err != nil {
		t.Fatal(err)
	}
	// Arming twice keeps the first intent rather than restarting it.
	if err := s.ArmAutoMerge("demo", "REQ", "someone-else", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	arm, err := s.AutoMerge("demo", "REQ")
	if err != nil || arm == nil {
		t.Fatalf("AutoMerge = %+v, %v", arm, err)
	}
	if arm.Actor != "keenan" || !arm.Created.Equal(now) {
		t.Fatalf("arm = %+v, want the first actor and time", arm)
	}
	list, err := s.AutoMerges()
	if err != nil || len(list) != 1 || list[0].Request != "REQ" {
		t.Fatalf("AutoMerges = %+v, %v", list, err)
	}
	if err := s.DisarmAutoMerge("demo", "REQ"); err != nil {
		t.Fatal(err)
	}
	if arm, err := s.AutoMerge("demo", "REQ"); err != nil || arm != nil {
		t.Fatalf("after disarm = %+v, %v", arm, err)
	}
}

// A combined-result ref is removed only after the runs that fetch its commit are
// done. Deleting it under a queued job turns a legitimate run into a fetch failure.
func TestHasPendingTracksQueuedWork(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	r := run("1", "demo", now)
	r.SHA = "dddddddddddddddddddddddddddddddddddddddd"
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.HasPending("demo", r.SHA); err != nil || !pending {
		t.Fatalf("HasPending = %t, %v; want true", pending, err)
	}
	if ok, err := s.CancelQueued(r.ID, "demo", "maintainer", now); err != nil || !ok {
		t.Fatalf("cancel = %t, %v", ok, err)
	}
	if pending, err := s.HasPending("demo", r.SHA); err != nil || pending {
		t.Fatalf("HasPending after cancel = %t, %v; want false", pending, err)
	}
}

// TestForSHAsAnswersForAPageOfCommits: the change list asks about every head it
// shows in one query, and gets the same per-commit answer ForSHA gives.
func TestForSHAsAnswersForAPageOfCommits(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	first := run("1", "demo", now)
	first.SHA = "1111111111111111111111111111111111111111"
	second := run("2", "demo", now)
	second.SHA = "2222222222222222222222222222222222222222"
	second.Job = "lint"

	for _, r := range []Run{first, second} {
		if _, err := s.Enqueue(r, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ForSHAs("demo", []string{first.SHA, second.SHA, "3333333333333333333333333333333333333333"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("ForSHAs = %d commits, want 2", len(got))
	}
	if r := got[first.SHA][Key(first.Workflow, first.Job)]; r == nil || r.ID != first.ID {
		t.Fatalf("first commit = %+v, want run %s", got[first.SHA], first.ID)
	}
	if r := got[second.SHA][Key(second.Workflow, second.Job)]; r == nil || r.ID != second.ID {
		t.Fatalf("second commit = %+v, want run %s", got[second.SHA], second.ID)
	}
	if _, ok := got["3333333333333333333333333333333333333333"]; ok {
		t.Fatal("ForSHAs invented a commit nobody ran")
	}
}

// Arming is the moment a landing is decided, so the store tells whoever is
// waiting to look; the worker itself belongs to the server.
func TestArmingNotifiesTheLandingWorker(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	called := 0
	s.OnArm = func() { called++ }
	if err := s.ArmAutoMerge("demo", "REQ", "keenan", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("arming called the hook %d times, want 1", called)
	}
	if err := s.DisarmAutoMerge("demo", "REQ"); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("disarming called the hook; still %d calls", called)
	}
}
