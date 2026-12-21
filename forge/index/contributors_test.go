package index

// A contributor count has to be the same story the metadata branch tells. These
// tests hold the four rules apart: a merged change credits its author, the issues
// it closed credit both the fixer and the reporter, a stale approval is not a
// review, and an unlanded promise to close an issue counts for nothing.

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

func TestContributorSummariesCountsTheFourKindsOfWork(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	newIssue := func(title, author string) *metadata.Issue {
		t.Helper()
		iss, err := metadata.NewIssue(title, "body", author, nil, nil, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.CreateIssue(g, iss, author); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
		return iss
	}
	reportedByBob := newIssue("bob's report", "bob")
	reportedByAlice := newIssue("alice's own report", "alice")
	reportedByDave := newIssue("dave's report", "dave")
	// Closing an issue by hand is not a landing, so it proves no fix.
	if _, err := metadata.SetIssueState(g, reportedByDave.ID, "closed", "dave"); err != nil {
		t.Fatal(err)
	}

	head := requestHead
	moved := strings.Repeat("b", 40)

	// Alice fixes both reports. The request closes the issue Dave opened in a
	// different request, which never lands.
	req, err := metadata.NewRequest("fix two reports", "why", "alice", "main", head, now)
	if err != nil {
		t.Fatal(err)
	}
	req.Closes = []string{reportedByBob.ID, reportedByAlice.ID}
	if err := metadata.CreateRequest(g, req, "alice"); err != nil {
		t.Fatal(err)
	}
	// Dave reviewed the first head. Alice pushes a new one afterwards, so his
	// approval no longer names what merges.
	if _, err := metadata.ApproveRequest(g, req.ID, "dave", "main", head, now, "dave"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestHead(g, req.ID, moved, "", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.ApproveRequest(g, req.ID, "carol", "main", moved, now, "carol"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := metadata.MarkMerged(g, req.ID, head, moved, moved, "carol", now); err != nil {
		t.Fatal(err)
	}

	// Dave promises to close his own report, but the request stays open.
	open, err := metadata.NewRequest("dave's fix", "why", "dave", "main", head, now)
	if err != nil {
		t.Fatal(err)
	}
	open.Closes = []string{reportedByDave.ID}
	if err := metadata.CreateRequest(g, open, "dave"); err != nil {
		t.Fatal(err)
	}

	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	sums, err := s.ContributorSummaries(m.ID)
	if err != nil {
		t.Fatal(err)
	}

	alice := sums["alice"]
	if alice.Merged != 1 || alice.Fixed != 2 || alice.Reported != 1 || alice.Reviews != 0 {
		t.Fatalf("alice = %+v, want 1 merged, 2 fixed, 1 reported", alice)
	}
	if alice.Total() != 4 {
		t.Fatalf("alice total = %d, want 4", alice.Total())
	}
	if bob := sums["bob"]; bob.Reported != 1 || bob.Merged != 0 {
		t.Fatalf("bob = %+v, want only the one report that was fixed", bob)
	}
	if carol := sums["carol"]; carol.Reviews != 1 {
		t.Fatalf("carol = %+v, want one review that gated the landing", carol)
	}
	// Dave's review was of an old head, his report was closed by hand, and his
	// change never landed. There is no row to show.
	if dave, ok := sums["dave"]; ok {
		t.Fatalf("dave = %+v, want no counted work", dave)
	}
}

func TestContributorSummariesIsOneRepository(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	other, og := newSecondRepo(t, s, "other")
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	landed := func(repo *git.Repo, author string) {
		t.Helper()
		req, err := metadata.NewRequest("landed in "+author, "why", author, "main", requestHead, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.CreateRequest(repo, req, author); err != nil {
			t.Fatal(err)
		}
		if _, _, err := metadata.MarkMerged(repo, req.ID, requestHead, requestHead, requestHead, author, now); err != nil {
			t.Fatal(err)
		}
	}
	landed(g, "alice")
	landed(og, "bob")

	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(other); err != nil {
		t.Fatal(err)
	}

	demo, err := s.ContributorSummaries(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if demo["alice"].Merged != 1 {
		t.Fatalf("demo = %+v, want alice's one merged change", demo)
	}
	if _, ok := demo["bob"]; ok {
		t.Fatalf("demo inherited the other repository's work: %+v", demo)
	}

	otherSums, err := s.ContributorSummaries(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if otherSums["bob"].Merged != 1 {
		t.Fatalf("other = %+v, want bob's one merged change", otherSums)
	}
	if _, ok := otherSums["alice"]; ok {
		t.Fatalf("the other repository inherited demo's work: %+v", otherSums)
	}

	across, err := s.ContributorSummariesFor([]string{m.ID, other.ID})
	if err != nil {
		t.Fatal(err)
	}
	if across["alice"].Merged != 1 || across["bob"].Merged != 1 {
		t.Fatalf("across = %+v, want alice and bob's one merged change each", across)
	}
	empty, err := s.ContributorSummariesFor(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Fatalf("empty repository set = %+v, want no contributors", empty)
	}
}
