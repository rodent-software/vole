package index

// The events table is the feed's read model. These tests hold what it has to say
// and, just as important, what it must stop saying: an edit changes the title on
// old events, a deletion removes them, and a state change that leaves the tree
// where it started still has to appear.

import (
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/metadata"
)

func eventSummaries(t *testing.T, s *Store, repoID string) []string {
	t.Helper()
	rows, err := s.Events([]string{repoID}, "", "", "", 1000, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Kind+"/"+r.Type+"/"+r.Title)
	}
	return out
}

func TestEventsCoverTheFeed(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "An issue", now, nil, []string{"keenan"})
	addIssueComment(t, g, iss.ID, "a note", now.Add(time.Minute))
	req := createIndexedRequest(t, g, "A change", now.Add(2*time.Minute), nil)
	comment, err := metadata.NewRequestComment("review note", "wilbur", now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddRequestComment(g, req.ID, comment, "wilbur"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.ApproveRequest(g, req.ID, "wilbur", "main", requestHead, now.Add(4*time.Minute), "wilbur"); err != nil {
		t.Fatal(err)
	}
	tip, err := g.RevParse(metadata.Ref)
	if err != nil || tip == "" {
		t.Fatalf("resolve metadata tip: %q, %v", tip, err)
	}
	if err := g.WriteAnnotatedTag("v1", tip, "notes\n", "keenan", false); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshTags(m); err != nil {
		t.Fatal(err)
	}

	got := eventSummaries(t, s, m.ID)
	for _, want := range []string{
		"issue/open/An issue",
		"issue/comment/An issue",
		"change/open/A change",
		"change/comment/A change",
		"change/approval/A change",
		"release/release/v1",
	} {
		found := false
		for _, g := range got {
			if g == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("events are missing %q: %v", want, got)
		}
	}
	var count int
	if err := s.db.QueryRow(`SELECT events_count FROM repos WHERE id=?`, m.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != len(got) {
		t.Fatalf("events_count = %d, want %d", count, len(got))
	}
	if n, err := s.EventCount([]string{m.ID}, "", "", ""); err != nil || n != len(got) {
		t.Fatalf("EventCount = %d, %v; want %d", n, err, len(got))
	}

	// The rebuild must produce the same feed.
	if err := s.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	rebuilt := eventSummaries(t, s, m.ID)
	if strings.Join(rebuilt, "\n") != strings.Join(got, "\n") {
		t.Fatalf("rebuilt events differ\n got: %v\nwant: %v", rebuilt, got)
	}
}

func TestEventTitlesFollowTheEntityAndDeletionRemovesItsEvents(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Old title", now, nil, nil)
	addIssueComment(t, g, iss.ID, "a note", now.Add(time.Minute))
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.UpdateIssue(g, iss.ID, func(iss *metadata.Issue) error {
		iss.Title = "New title"
		return nil
	}, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	for _, ev := range eventSummaries(t, s, m.ID) {
		if !strings.HasSuffix(ev, "/New title") {
			t.Fatalf("event still carries the old title: %v", ev)
		}
	}

	if _, err := git.CommitFiles(g, metadata.Ref, func(files map[string][]byte) error {
		for path := range files {
			if strings.HasPrefix(path, "issues/"+iss.ID+"/") {
				delete(files, path)
			}
		}
		return nil
	}, "delete the issue", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if got := eventSummaries(t, s, m.ID); len(got) != 0 {
		t.Fatalf("events survived the deletion: %v", got)
	}
	if n, err := s.EventCount([]string{m.ID}, "", "", ""); err != nil || n != 0 {
		t.Fatalf("EventCount after deletion = %d, %v", n, err)
	}
}

// TestStateChangeEventsSurviveATreeRoundTrip is the case an endpoint diff cannot
// see: close and reopen inside one refresh leaves the file where it started, and
// both events still have to be in the feed.
func TestStateChangeEventsSurviveATreeRoundTrip(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Round trip", now, nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"closed", "open"} {
		if _, err := metadata.SetIssueState(g, iss.ID, state, "keenan"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	var states int
	rows, err := s.Events([]string{m.ID}, "issue", "", "", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Type == "state" {
			states++
		}
	}
	if states != 2 {
		t.Fatalf("state events = %d, want 2: %+v", states, rows)
	}
}

func TestRefreshTagsReplacesReleaseEvents(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	tip, err := g.RevParse(metadata.Ref)
	if err != nil || tip == "" {
		t.Fatalf("resolve metadata tip: %q, %v", tip, err)
	}
	if err := g.WriteAnnotatedTag("v1", tip, "notes\n", "keenan", false); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshTags(m); err != nil {
		t.Fatal(err)
	}
	if got := eventSummaries(t, s, m.ID); len(got) != 1 || got[0] != "release/release/v1" {
		t.Fatalf("release events = %v", got)
	}
	if err := g.DeleteRef("refs/tags/v1"); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshTags(m); err != nil {
		t.Fatal(err)
	}
	if got := eventSummaries(t, s, m.ID); len(got) != 0 {
		t.Fatalf("release events survived the tag deletion: %v", got)
	}
}

func TestEventsPaginate(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 55; i++ {
		createIndexedIssue(t, g, "issue", now.Add(time.Duration(i)*time.Minute), nil, nil)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	first, err := s.Events([]string{m.ID}, "", "", "", 50, 0)
	if err != nil || len(first) != 50 {
		t.Fatalf("first page = %d, %v", len(first), err)
	}
	second, err := s.Events([]string{m.ID}, "", "", "", 50, 50)
	if err != nil || len(second) != 5 {
		t.Fatalf("second page = %d, %v", len(second), err)
	}
	if n, err := s.EventCount([]string{m.ID}, "", "", ""); err != nil || n != 55 {
		t.Fatalf("count = %d, %v", n, err)
	}
}

// TestEventPageDoesNotSortHistory pins the design: one repository is an index
// range, and the instance feed walks the time index and filters. If a later
// change makes SQLite sort the events, the page cost goes back to the history.
func TestEventPageDoesNotSortHistory(t *testing.T) {
	t.Parallel()
	s, err := Open(t.TempDir() + "/index.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	plan := func(repoIDs []string, q eventQuery) string {
		query, args := eventPageQuery(repoIDs, q, 50, 100)
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			b.WriteString(detail + "\n")
		}
		return b.String()
	}
	if got := plan([]string{"r1"}, eventQuery{}); !strings.Contains(got, "events_repo") || strings.Contains(got, "TEMP B-TREE") {
		t.Fatalf("one repository does not page by index:\n%s", got)
	}
	if got := plan([]string{"r1", "r2"}, eventQuery{}); !strings.Contains(got, "events_time") || strings.Contains(got, "TEMP B-TREE") {
		t.Fatalf("several repositories do not page by time index:\n%s", got)
	}
	// A profile is one account's rows, whatever the viewer can read: without the
	// actor index that becomes a scan of every visible repository's history.
	if got := plan([]string{"r1", "r2"}, eventQuery{actor: "ada"}); !strings.Contains(got, "events_actor") || strings.Contains(got, "TEMP B-TREE") {
		t.Fatalf("a profile does not page by actor index:\n%s", got)
	}
}

func TestEventsOrderAcrossRepositories(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	other, og := newSecondRepo(t, s, "other")
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	createIndexedIssue(t, g, "demo one", now, nil, nil)
	createIndexedIssue(t, g, "demo two", now.Add(2*time.Minute), nil, nil)
	first, err := metadata.NewIssue("other one", "body", "keenan", nil, nil, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(og, first, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(other); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Events([]string{m.ID, other.ID}, "", "", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("events = %d, want 3: %+v", len(rows), rows)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i-1].At < rows[i].At {
			t.Fatalf("events are not newest first: %+v", rows)
		}
	}
	if n, err := s.EventCount([]string{m.ID, other.ID}, "", "", ""); err != nil || n != 3 {
		t.Fatalf("count = %d, %v", n, err)
	}
	page, err := s.Events([]string{m.ID, other.ID}, "", "", "", 2, 2)
	if err != nil || len(page) != 1 {
		t.Fatalf("second page = %+v, %v", page, err)
	}
}

func TestLastEventTimesIsPerRepository(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	other, og := newSecondRepo(t, s, "other")
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	createIndexedIssue(t, g, "demo old", now, nil, nil)
	createIndexedIssue(t, g, "demo new", now.Add(5*time.Minute), nil, nil)
	iss, err := metadata.NewIssue("other", "body", "keenan", nil, nil, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(og, iss, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(other); err != nil {
		t.Fatal(err)
	}
	times, err := s.LastEventTimes([]string{m.ID, other.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !times[m.ID].Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("demo last event = %s, want %s", times[m.ID], now.Add(5*time.Minute))
	}
	if !times[other.ID].Equal(now.Add(time.Minute)) {
		t.Fatalf("other last event = %s, want %s", times[other.ID], now.Add(time.Minute))
	}
}
