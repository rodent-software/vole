package runs

// A combined result is the commit a landing lands, published under a candidate ref
// and queued as a run for the base branch. When it passes and the branch then points
// at it, the push that follows owes nothing: the same tree, workflow and job already
// ran for that branch. These tests pin what "already ran" is allowed to mean.

import (
	"strings"
	"testing"
	"time"
)

func TestCombinedResultPassedOnlyCountsAPassingRunForThatBranch(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()

	candidate := run("01M6Z05K5PM58EE3H6VE2P2EYD", "demo", now)
	candidate.Ref = CandidateRefRoot + "01M6Z05K5PM58EE3H6VE2P2EYD/aaaaaaaa-bbbbbbbb"
	candidate.Branch = "main"
	candidate.Status = StatusSuccess
	if _, err := s.Enqueue(candidate, nil); err != nil {
		t.Fatal(err)
	}

	passed, err := s.CombinedResultPassed("demo", "main", candidate.SHA, candidate.Workflow, candidate.Job)
	if err != nil {
		t.Fatal(err)
	}
	if !passed {
		t.Fatal("a passed combined result for this branch was not recognised")
	}

	for _, c := range []struct {
		name              string
		repo, branch, sha string
		workflow, job     string
	}{
		{"another repository", "other", "main", candidate.SHA, candidate.Workflow, candidate.Job},
		{"another branch", "demo", "dev", candidate.SHA, candidate.Workflow, candidate.Job},
		{"another commit", "demo", "main", strings.Repeat("c", 40), candidate.Workflow, candidate.Job},
		{"another workflow", "demo", "main", candidate.SHA, ".vole/workflows/other.yaml", candidate.Job},
		{"another job", "demo", "main", candidate.SHA, candidate.Workflow, "other"},
	} {
		passed, err := s.CombinedResultPassed(c.repo, c.branch, c.sha, c.workflow, c.job)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if passed {
			t.Fatalf("%s was taken as the same work", c.name)
		}
	}
}

// Only a passed run is evidence. A combined result that failed, or is still queued,
// does not make the branch's own run redundant: the landing still owes a result for
// the commit.
func TestCombinedResultPassedNeedsAGreenRun(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	for _, status := range []string{StatusQueued, StatusRunning, StatusFailed, StatusCanceled, StatusError} {
		status := status
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			s := newStore(t)
			candidate := run("01M6YWA3JX0WWHJ55JCVDZ2QTP", "demo", now)
			candidate.Ref = CandidateRefRoot + "01M6YWA3JX0WWHJ55JCVDZ2QTP/aaaaaaaa-bbbbbbbb"
			candidate.Status = status
			if _, err := s.Enqueue(candidate, nil); err != nil {
				t.Fatal(err)
			}
			passed, err := s.CombinedResultPassed("demo", "main", candidate.SHA,
				candidate.Workflow, candidate.Job)
			if err != nil {
				t.Fatal(err)
			}
			if passed {
				t.Fatalf("a %s combined result was taken as evidence", status)
			}
		})
	}
}
