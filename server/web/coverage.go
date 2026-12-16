package web

// Changed-line coverage for the change-request Files tab. The parsed report is
// stored per run; this file unions the reports attached to the commit under
// review by line, so two test jobs that cover different parts of a change add up
// instead of one percentage being averaged over another.

import (
	"fmt"
	"sort"

	"rodent.software/vole/ci/runs"
	covdata "rodent.software/vole/internal/coverage"
)

// changedCoverageView summarizes the added lines of the file currently open.
type changedCoverageView struct {
	Reports     int
	Added       int
	Known       int
	Covered     int
	NotReported int
}

func (v changedCoverageView) PercentText() string {
	if v.Known == 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", float64(v.Covered)*100/float64(v.Known))
}

// coverageForCommit returns every usable parsed coverage report attached to a
// commit, in a stable order. A run with no report, or one whose report could not
// be parsed, contributes nothing.
func (w *Web) coverageForCommit(repoName, sha string) []*runs.CoverageSummary {
	if w.Runs == nil || sha == "" {
		return nil
	}
	byKey, err := w.Runs.ForSHA(repoName, sha)
	if err != nil {
		w.Logger("coverage for %s: %v", sha, err)
		return nil
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out []*runs.CoverageSummary
	for _, key := range keys {
		run := byKey[key]
		if run == nil || run.Status != runs.StatusSuccess {
			continue
		}
		cov, err := w.Runs.Coverage(run.ID)
		if err != nil {
			w.Logger("coverage for run %s: %v", run.ID, err)
			continue
		}
		if cov == nil || cov.ParseError != "" || len(cov.Files) == 0 {
			continue
		}
		out = append(out, cov)
	}
	return out
}

// annotateDiffCoverage marks every added line with covered/uncovered when a report
// names it, and returns the summary for the file's changed lines. Lines absent
// from every report are left unmarked and counted as NotReported.
func annotateDiffCoverage(files []diffFile, reports []*runs.CoverageSummary) changedCoverageView {
	v := changedCoverageView{Reports: len(reports)}
	// Index ranges by path once so a large report does not turn every added line
	// into a walk over every file in every report.
	byPath := map[string][]covdata.Range{}
	for _, r := range reports {
		for _, f := range r.Files {
			byPath[f.Path] = append(byPath[f.Path], f.Ranges...)
		}
	}
	for i := range files {
		f := &files[i]
		ranges := byPath[f.NewPath]
		for h := range f.Hunks {
			for l := range f.Hunks[h].Lines {
				line := &f.Hunks[h].Lines[l]
				if line.Kind != "add" || line.NewNo <= 0 || f.NewPath == "" {
					continue
				}
				v.Added++
				covered, known := false, false
				for _, r := range ranges {
					if line.NewNo < r.Start {
						break
					}
					if line.NewNo <= r.End {
						known = true
						covered = covered || r.Covered
					}
				}
				if !known {
					v.NotReported++
					continue
				}
				v.Known++
				if covered {
					v.Covered++
					line.Coverage = "covered"
				} else {
					line.Coverage = "uncovered"
				}
			}
		}
	}
	return v
}
