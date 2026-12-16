package web

import (
	"testing"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/internal/coverage"
)

func TestChangedCoverageUnionsReportsByLine(t *testing.T) {
	t.Parallel()
	files := []diffFile{{
		NewPath: "pkg/a.go",
		Hunks: []diffHunk{{Lines: []diffLine{
			{Kind: "add", NewNo: 1},
			{Kind: "add", NewNo: 2},
			{Kind: "add", NewNo: 3},
			{Kind: "add", NewNo: 4},
			{Kind: "del", OldNo: 9},
		}}},
	}}
	first := &runs.CoverageSummary{Files: []runs.CoverageFile{{
		Path: "pkg/a.go",
		Ranges: []coverage.Range{
			{Start: 1, End: 1, Covered: true},
			{Start: 2, End: 2, Covered: false},
		},
	}}}
	second := &runs.CoverageSummary{Files: []runs.CoverageFile{{
		Path: "pkg/a.go",
		Ranges: []coverage.Range{
			{Start: 2, End: 2, Covered: true},
			{Start: 3, End: 3, Covered: false},
		},
	}}}
	v := annotateDiffCoverage(files, []*runs.CoverageSummary{first, second})
	if v.Added != 4 || v.Known != 3 || v.Covered != 2 || v.NotReported != 1 || v.Reports != 2 {
		t.Fatalf("view = %+v", v)
	}
	lines := files[0].Hunks[0].Lines
	if lines[0].Coverage != "covered" || lines[1].Coverage != "covered" ||
		lines[2].Coverage != "uncovered" || lines[3].Coverage != "" || lines[4].Coverage != "" {
		t.Fatalf("line marks = %+v", lines)
	}
	if v.PercentText() != "66.7%" {
		t.Fatalf("percent = %q, want 66.7%%", v.PercentText())
	}
}
