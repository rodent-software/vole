package runs

import (
	"testing"
	"time"

	"rodent.software/vole/internal/coverage"
)

func TestCoverageFormattingAndLineLookup(t *testing.T) {
	t.Parallel()
	var nilSummary *CoverageSummary
	if nilSummary.Percent() != 0 || nilSummary.PercentText() != "0.0%" {
		t.Fatal("nil coverage summary did not format as zero")
	}
	if got, ok := nilSummary.CoveredLine("a.go", 1); got || ok {
		t.Fatalf("nil CoveredLine = %v, %v", got, ok)
	}
	empty := &CoverageSummary{}
	if empty.Percent() != 0 || empty.PercentText() != "0.0%" {
		t.Fatal("empty coverage summary did not format as zero")
	}
	summary := &CoverageSummary{
		LinesTotal: 4, LinesCovered: 3,
		Files: []CoverageFile{
			{Path: "a.go", LinesTotal: 4, LinesCovered: 3, Ranges: []coverage.Range{
				{Start: 10, End: 12, Covered: true},
				{Start: 14, End: 15, Covered: false},
				{Start: 20, End: 20, Covered: true},
			}},
			{Path: "b.go", LinesTotal: 0},
		},
	}
	if got := summary.Percent(); got < 74.9 || got > 75.1 {
		t.Fatalf("Percent = %v, want 75", got)
	}
	if got := summary.PercentText(); got != "75.0%" {
		t.Fatalf("PercentText = %q", got)
	}
	for _, tc := range []struct {
		path string
		line int
		ok   bool
		cov  bool
	}{
		{"a.go", 9, false, false},
		{"a.go", 10, true, true},
		{"a.go", 12, true, true},
		{"a.go", 13, false, false},
		{"a.go", 14, true, false},
		{"a.go", 15, true, false},
		{"a.go", 20, true, true},
		{"a.go", 21, false, false},
		{"missing.go", 1, false, false},
		{"b.go", 1, false, false},
	} {
		cov, ok := summary.CoveredLine(tc.path, tc.line)
		if cov != tc.cov || ok != tc.ok {
			t.Errorf("CoveredLine(%q, %d) = %v, %v; want %v, %v", tc.path, tc.line, cov, ok, tc.cov, tc.ok)
		}
	}
	if got := summary.Files[0].PercentText(); got != "75.0%" {
		t.Fatalf("file PercentText = %q", got)
	}
	if got := summary.Files[1].PercentText(); got != "0.0%" {
		t.Fatalf("empty file PercentText = %q", got)
	}
}

func TestAttemptCoverageReadsOlderAttempt(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	r := withCoverage(run("01M5JR2JK29KKMAA1T9MDNTR01", "demo", now), "coverage.out", coverage.FormatGo)
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	rec := recordFor(leased, "runner", 0, now)
	rec.Coverage = &CoverageRef{Path: "coverage.out", Format: coverage.FormatGo, OID: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Size: 42}
	rep := &coverage.Report{
		Format: coverage.FormatGo, LinesTotal: 2, LinesCovered: 1,
		Files: []coverage.File{{Path: "x.go", LinesTotal: 2, LinesCovered: 1,
			Ranges: []coverage.Range{{Start: 1, End: 1, Covered: true}, {Start: 2, End: 2, Covered: false}}}},
	}
	if ok, err := s.RecordAttemptWithCoverage(leased.ID, "runner", rec, &CoverageResult{Report: rep}, now); err != nil || !ok {
		t.Fatalf("RecordAttemptWithCoverage = %v, %v", ok, err)
	}
	got, err := s.AttemptCoverage(leased.ID, leased.Attempts)
	if err != nil || got == nil {
		t.Fatalf("AttemptCoverage = %+v, %v", got, err)
	}
	if got.LinesTotal != 2 || got.LinesCovered != 1 || len(got.Files) != 1 || got.Files[0].Path != "x.go" {
		t.Fatalf("attempt coverage = %+v", got)
	}
	if missing, err := s.AttemptCoverage(leased.ID, 99); err != nil || missing != nil {
		t.Fatalf("missing attempt coverage = %+v, %v", missing, err)
	}
	if missing, err := s.Coverage("01M5JR2JK29KKMAA1T9MDNTR99"); err != nil || missing != nil {
		t.Fatalf("missing run coverage = %+v, %v", missing, err)
	}
}
