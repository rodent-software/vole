package server_test

// The activity feed is complete and paginated: the pages show the whole history,
// one page at a time, with the filters travelling through the page links.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/metadata"
)

func TestActivityFeedIsPaginatedAcrossItsWholeHistory(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	m := mustRepo(t, f)
	base := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	const total = 55
	for i := 0; i < total; i++ {
		iss, err := metadata.NewIssue(fmt.Sprintf("issue %02d", i), "body\n", "keenan", nil, nil, base.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.CreateIssue(m.Git(), iss, "keenan"); err != nil {
			t.Fatal(err)
		}
	}

	count := func(body string) int { return strings.Count(body, `class="activity-event"`) }

	// Repository feed: page one is the newest 50 of 55, page two is the rest.
	code, body := f.get("/r/" + f.repo + "/activity")
	if code != 200 {
		t.Fatalf("activity page = %d", code)
	}
	if n := count(body); n != 50 {
		t.Fatalf("page one shows %d events, want 50", n)
	}
	if !strings.Contains(body, "issue 54") || strings.Contains(body, "issue 00") {
		t.Fatalf("page one is not the newest 50:\n%s", body)
	}
	if !strings.Contains(body, "Showing 1–50 of 55") || !strings.Contains(body, "page=2") {
		t.Fatalf("page one has no pager:\n%s", body)
	}

	_, body = f.get("/r/" + f.repo + "/activity?page=2")
	if n := count(body); n != 5 {
		t.Fatalf("page two shows %d events, want 5", n)
	}
	if !strings.Contains(body, "issue 00") || strings.Contains(body, "issue 54") {
		t.Fatalf("page two is not the oldest 5:\n%s", body)
	}
	if !strings.Contains(body, "Showing 51–55 of 55") {
		t.Fatalf("page two does not describe itself:\n%s", body)
	}

	// The instance feed carries the same history.
	_, body = f.get("/activity")
	if n := count(body); n != 50 {
		t.Fatalf("instance page one shows %d events, want 50", n)
	}
	_, body = f.get("/activity?page=2")
	if n := count(body); n != 5 || !strings.Contains(body, "issue 00") {
		t.Fatalf("instance page two shows %d events:\n%s", n, body)
	}

	// A filter travels with the page links, so paging never widens the feed.
	_, body = f.get("/r/" + f.repo + "/activity?kind=issues&actor=keenan")
	if !strings.Contains(body, "kind=issue") || !strings.Contains(body, "actor=keenan") || !strings.Contains(body, "page=2") {
		t.Fatalf("filtered pager lost a filter:\n%s", body)
	}
}
