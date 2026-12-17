package runs

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/internal/coverage"
)

func withCoverage(r Run, path, format string) Run {
	r.CoveragePath, r.CoverageFormat = path, format
	return r
}

func TestCoverageIsStoredWithTheAttempt(t *testing.T) {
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
	oid := strings.Repeat("ab", 32)
	rec.Coverage = &CoverageRef{Path: "coverage.out", Format: coverage.FormatGo, OID: oid, Size: 123}
	rep := &coverage.Report{
		Format: coverage.FormatGo, LinesTotal: 3, LinesCovered: 2,
		Files: []coverage.File{{
			Path: "pkg/a.go", LinesTotal: 3, LinesCovered: 2,
			Ranges: []coverage.Range{{Start: 1, End: 2, Covered: true}, {Start: 3, End: 3, Covered: false}},
		}},
	}
	if ok, err := s.RecordAttemptWithCoverage(leased.ID, "runner", rec, &CoverageResult{Report: rep}, now); err != nil || !ok {
		t.Fatalf("RecordAttemptWithCoverage = %v, %v", ok, err)
	}
	cov, err := s.Coverage(leased.ID)
	if err != nil || cov == nil {
		t.Fatalf("Coverage = %+v, %v", cov, err)
	}
	if cov.Path != "coverage.out" || cov.Format != coverage.FormatGo || cov.OID != oid ||
		cov.LinesTotal != 3 || cov.LinesCovered != 2 || cov.ParseError != "" {
		t.Fatalf("coverage = %+v", cov)
	}
	if len(cov.Files) != 1 || cov.Files[0].Path != "pkg/a.go" ||
		!cov.Files[0].Ranges[0].Covered || cov.Files[0].Ranges[1].Covered {
		t.Fatalf("coverage files = %+v", cov.Files)
	}
	if got, ok := cov.CoveredLine("pkg/a.go", 2); !ok || !got {
		t.Fatalf("line 2 = %v %v", got, ok)
	}
	if got, ok := cov.CoveredLine("pkg/a.go", 3); !ok || got {
		t.Fatalf("line 3 = %v %v", got, ok)
	}
	stored, err := s.Attempt(leased.ID, leased.Attempts)
	if err != nil || stored == nil || stored.Coverage == nil || stored.Coverage.OID != oid {
		t.Fatalf("stored attempt coverage = %+v, %v", stored, err)
	}
	oids, err := s.CoverageOIDs()
	if err != nil || len(oids["demo"]) != 1 || oids["demo"][0] != oid {
		t.Fatalf("CoverageOIDs = %v, %v", oids, err)
	}
}

func TestCoverageParseErrorKeepsTheRunResult(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	now := time.Now().UTC()
	r := withCoverage(run("01M5JR2JK29KKMAA1T9MDNTR01", "demo", now), "coverage.out", coverage.FormatLCOV)
	if _, err := s.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := s.Lease(LeaseRequest{Owner: "runner", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease: %v %v", leased, err)
	}
	rec := recordFor(leased, "runner", 0, now)
	rec.Coverage = &CoverageRef{Path: "coverage.out", Format: coverage.FormatLCOV, OID: strings.Repeat("cd", 32), Size: 12}
	if ok, err := s.RecordAttemptWithCoverage(leased.ID, "runner", rec, &CoverageResult{Err: "malformed report"}, now); err != nil || !ok {
		t.Fatalf("RecordAttemptWithCoverage = %v, %v", ok, err)
	}
	got, err := s.Get(leased.ID)
	if err != nil || got.Status != StatusSuccess {
		t.Fatalf("run after parse error = %+v, %v", got, err)
	}
	cov, err := s.Coverage(leased.ID)
	if err != nil || cov == nil || cov.ParseError != "malformed report" {
		t.Fatalf("coverage after parse error = %+v, %v", cov, err)
	}
}

func TestCoverageMustMatchThePinnedDeclaration(t *testing.T) {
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
	rec.Coverage = &CoverageRef{Path: "other.out", Format: coverage.FormatGo, OID: strings.Repeat("ef", 32), Size: 12}
	if ok, err := s.RecordAttempt(leased.ID, "runner", rec, now); err == nil || ok {
		t.Fatalf("a report that does not match the declaration was accepted: %v %v", ok, err)
	}
}
