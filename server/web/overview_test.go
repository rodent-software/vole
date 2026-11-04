package web

import (
	"testing"
	"time"
)

func TestContributorStatsOmitZeroCounts(t *testing.T) {
	view := contributorView{Merged: 1, Fixed: 2, Reviews: 1}
	got := view.Stats()
	if len(got) != 3 {
		t.Fatalf("Stats() = %+v, want three non-zero counts", got)
	}
	if got[0].Icon != "git-merge" || got[0].Count != 1 || got[0].Label != "1 change merged" {
		t.Fatalf("first stat = %+v", got[0])
	}
	if got[1].Icon != "circle-check" || got[1].Label != "2 issues fixed" {
		t.Fatalf("second stat = %+v", got[1])
	}
	if got[2].Icon != "check" || got[2].Label != "1 review" {
		t.Fatalf("third stat = %+v", got[2])
	}
	if len((contributorView{}).Stats()) != 0 {
		t.Fatal("an account with no counts still renders a mark")
	}
}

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
