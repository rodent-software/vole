package index

// State changes are the activity feed's closed/reopened/merged events. They come
// from metadata commit subjects, so the index derives them from the commits it
// already reads, and a rebuild and a delta must agree.

import (
	"testing"
	"time"

	"github.com/rodent-software/vole/metadata"
)

func TestStateChangesAreIndexedFromCommitSubjects(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Closes and reopens", now, nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if list, err := s.StateChanges(m.ID, 0); err != nil || len(list) != 0 {
		t.Fatalf("a new issue produced state changes: %+v, %v", list, err)
	}

	if _, err := metadata.SetIssueState(g, iss.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	list, err := s.StateChanges(m.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("state changes = %+v, want one close", list)
	}
	if list[0].Kind != "issue" || list[0].ID != iss.ID || list[0].State != "closed" || list[0].Actor != "keenan" {
		t.Fatalf("close event = %+v", list[0])
	}
	if list[0].Time.IsZero() {
		t.Fatal("close event has no time")
	}

	if _, err := metadata.SetIssueState(g, iss.ID, "open", "wilbur"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	list, err = s.StateChanges(m.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("state changes = %+v, want a close and a reopen", list)
	}
	// Newest first: the reopen is the first row.
	if list[0].State != "open" || list[0].Actor != "wilbur" {
		t.Fatalf("newest event = %+v, want the reopen", list[0])
	}
	if list[1].State != "closed" {
		t.Fatalf("older event = %+v, want the close", list[1])
	}
}

func TestStateChangesDoNotDuplicateOnARefresh(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "One close", now, nil, nil)
	if _, err := metadata.SetIssueState(g, iss.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := s.Ensure(m); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.StateChanges(m.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("state changes = %+v after three refreshes, want one", list)
	}
}

func TestStateChangesSurviveARebuild(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "An issue", now, nil, nil)
	req := createIndexedRequest(t, g, "A change", now.Add(time.Minute), nil)
	if _, err := metadata.SetIssueState(g, iss.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestState(g, req.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	before, err := s.StateChanges(m.ID, 0)
	if err != nil || len(before) != 2 {
		t.Fatalf("incremental state changes = %+v, %v", before, err)
	}

	if err := s.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	after, err := s.StateChanges(m.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("rebuilt state changes = %+v, want %d", after, len(before))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("event %d differs: incremental %+v, rebuilt %+v", i, before[i], after[i])
		}
	}
}
