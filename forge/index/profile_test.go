package index

// A profile's numbers are a grouped read of the same event rows the feed shows.
// These tests hold that: the count a profile displays is the number of rows the
// feed would page through, the counts follow the repository set the caller
// passes, and a release stays out because its actor is a Git tagger rather than
// a credential.

import (
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/metadata"
)

func TestActorActivityCountsTheFeedRows(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	other, og := newSecondRepo(t, s, "other")
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	// alice opens two issues in demo and one in other; adam opens one of demo's.
	for _, spec := range []struct {
		g      *git.Repo
		title  string
		author string
		at     time.Time
	}{
		{g, "first", "alice", now},
		{g, "second", "alice", now.Add(time.Minute)},
		{og, "elsewhere", "alice", now.Add(2 * time.Minute)},
		{g, "by adam", "adam", now.Add(3 * time.Minute)},
	} {
		iss, err := metadata.NewIssue(spec.title, "body", spec.author, nil, nil, spec.at)
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.CreateIssue(spec.g, iss, spec.author); err != nil {
			t.Fatal(err)
		}
	}

	// A comment from alice, a change from alice, and an approval by alice.
	iss, err := metadata.NewIssue("commented", "body", "adam", nil, nil, now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss, "adam"); err != nil {
		t.Fatal(err)
	}
	comment, err := metadata.NewIssueComment("a note", "alice", now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddIssueComment(g, iss.ID, comment, "alice"); err != nil {
		t.Fatal(err)
	}
	req, err := metadata.NewRequest("a change", "why", "adam", "main", requestHead, now.Add(6*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(g, req, "adam"); err != nil {
		t.Fatal(err)
	}
	// An account cannot approve its own change, so a review is always of somebody
	// else's work.
	if _, err := metadata.ApproveRequest(g, req.ID, "alice", "main", requestHead, now.Add(7*time.Minute), "alice"); err != nil {
		t.Fatal(err)
	}

	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(other); err != nil {
		t.Fatal(err)
	}

	counts, err := s.ActorActivity([]string{m.ID, other.ID}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, c := range counts {
		got[c.RepoID+"/"+c.Kind+"/"+c.Type+"/"+c.State] += c.N
	}
	for key, want := range map[string]int{
		m.ID + "/issue/open/":      2,
		other.ID + "/issue/open/":  1,
		m.ID + "/issue/comment/":   1,
		m.ID + "/change/approval/": 1,
	} {
		if got[key] != want {
			t.Errorf("%s = %d, want %d (all counts: %v)", key, got[key], want, got)
		}
	}
	// adam opened the change; alice only reviewed it, so the profile must not
	// credit her with it.
	if n := got[m.ID+"/change/open/"]; n != 0 {
		t.Errorf("alice is credited with adam's change: %d", n)
	}

	// The caller decides visibility: a profile counted over one readable
	// repository cannot include the other.
	counts, err = s.ActorActivity([]string{m.ID}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range counts {
		if c.RepoID != m.ID {
			t.Fatalf("a one-repository read returned counts for %s", c.RepoID)
		}
	}
}

func TestActorEventsFollowTheKindTypeAndVisibility(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	iss, err := metadata.NewIssue("an issue", "body", "alice", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss, "alice"); err != nil {
		t.Fatal(err)
	}
	req, err := metadata.NewRequest("a change", "why", "adam", "main", requestHead, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(g, req, "adam"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.ApproveRequest(g, req.ID, "alice", "main", requestHead, now.Add(2*time.Minute), "alice"); err != nil {
		t.Fatal(err)
	}
	// A tag whose tagger is alice: a Git identity, not a credential.
	tip, err := g.RevParse(metadata.Ref)
	if err != nil || tip == "" {
		t.Fatalf("resolve metadata tip: %q, %v", tip, err)
	}
	if err := g.WriteAnnotatedTag("v1", tip, "notes\n", "alice", false); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshTags(m); err != nil {
		t.Fatal(err)
	}

	// The instance feed does show the release.
	all, err := s.Events([]string{m.ID}, "", "", "", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var releases int
	for _, row := range all {
		if row.Kind == "release" {
			releases++
		}
	}
	if releases == 0 {
		t.Fatal("the feed is missing the release event")
	}

	// A profile does not: a tagger is a name somebody typed into a tag.
	events, err := s.ActorEvents([]string{m.ID}, "", "", "alice", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("profile feed = %d events, want 2: %+v", len(events), events)
	}
	for _, row := range events {
		if row.Kind == "release" {
			t.Fatalf("profile feed includes a release: %+v", row)
		}
	}

	reviews, err := s.ActorEvents([]string{m.ID}, "", "approval", "alice", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(reviews) != 1 || reviews[0].Type != "approval" {
		t.Fatalf("reviews = %+v, want one approval", reviews)
	}
	if n, err := s.ActorEventCount([]string{m.ID}, "", "approval", "alice"); err != nil || n != 1 {
		t.Fatalf("review count = %d, %v", n, err)
	}

	// A repository the caller does not pass contributes nothing.
	events, err = s.ActorEvents([]string{"somewhere-else"}, "", "", "alice", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("an unreadable repository returned %d events", len(events))
	}
}

func TestActorSummaryAnswersForAPageOfNames(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, spec := range []struct{ title, author string }{
		{"one", "alice"}, {"two", "alice"}, {"three", "adam"},
	} {
		iss, err := metadata.NewIssue(spec.title, "body", spec.author, nil, nil, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.CreateIssue(g, iss, spec.author); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	sums, err := s.ActorSummary([]string{m.ID}, []string{"alice", "adam", "nobody"})
	if err != nil {
		t.Fatal(err)
	}
	if got := sums["alice"]; got.Repos != 1 || got.Issues != 2 || got.Changes != 0 || got.Reviews != 0 {
		t.Fatalf("alice = %+v, want 1 repository and 2 issues", got)
	}
	if got := sums["adam"]; got.Issues != 1 {
		t.Fatalf("adam = %+v, want 1 issue", got)
	}
	// A name with nothing visible is absent rather than zero, so the directory can
	// say "nothing you can see yet" instead of "0".
	if _, ok := sums["nobody"]; ok {
		t.Fatalf("a name with no visible work was reported: %+v", sums["nobody"])
	}
	// An empty repository set is not an error, it is an empty answer.
	if sums, err = s.ActorSummary(nil, []string{"alice"}); err != nil || len(sums) != 0 {
		t.Fatalf("empty repository set = %v, %v", sums, err)
	}
}
