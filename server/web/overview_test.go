package web

import (
	"testing"
	"time"
)

func TestNewestOverviewSortsAndLimits(t *testing.T) {
	base := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	list := []overviewEntity{
		{ID: "b", Created: base},
		{ID: "newest", Created: base.Add(2 * time.Hour)},
		{ID: "c", Created: base.Add(-time.Hour)},
		{ID: "a", Created: base},
		{ID: "oldest", Created: base.Add(-2 * time.Hour)},
		{ID: "d", Created: base.Add(-3 * time.Hour)},
		{ID: "e", Created: base.Add(-4 * time.Hour)},
	}
	got := newestOverview(list)
	if len(got) != overviewSideLimit {
		t.Fatalf("newestOverview returned %d rows, want %d", len(got), overviewSideLimit)
	}
	if got[0].ID != "newest" {
		t.Fatalf("first row = %q, want newest", got[0].ID)
	}
	// Equal timestamps are ordered by id, not by the order the rows arrived in.
	if got[1].ID != "b" || got[2].ID != "a" {
		t.Fatalf("tied rows = %q, %q; want b then a", got[1].ID, got[2].ID)
	}
	if got[len(got)-1].ID != "oldest" {
		t.Fatalf("last row = %q, want oldest after the limit", got[len(got)-1].ID)
	}
}
