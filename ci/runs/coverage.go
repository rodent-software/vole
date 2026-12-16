package runs

// Coverage results are derived from the raw report an attempt uploads. The raw
// object stays in the content-addressed store and is named by the attempt record;
// these rows are the parsed summary and the per-file line ranges the run page and
// change-request diff read. Like the attempt itself, the newest attempt is mirrored
// into run_coverage while older attempts stay in run_attempt_coverage.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"rodent.software/vole/internal/coverage"
)

// CoverageFile is one source file in a parsed report.
type CoverageFile struct {
	Path         string
	LinesTotal   int
	LinesCovered int
	Ranges       []coverage.Range
}

// CoverageSummary is the parsed result for one run. ParseError is non-empty when
// the raw report could not be parsed; the run's outcome is still kept.
type CoverageSummary struct {
	Path         string
	Format       string
	OID          string
	Size         int64
	LinesTotal   int
	LinesCovered int
	ParseError   string
	Files        []CoverageFile
}

// CoverageResult is what the server parsed from the raw report before storing an
// attempt. A nil Report with a non-empty Err records an unreadable report without
// discarding the run result.
type CoverageResult struct {
	Report *coverage.Report
	Err    string
}

// Percent returns the covered percentage rounded to one decimal place.
func (c *CoverageSummary) Percent() float64 {
	if c == nil || c.LinesTotal == 0 {
		return 0
	}
	return float64(c.LinesCovered) * 100 / float64(c.LinesTotal)
}

// PercentText renders Percent as a one-decimal percentage for display.
func (c *CoverageSummary) PercentText() string {
	if c == nil || c.LinesTotal == 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", c.Percent())
}

// PercentText renders a file's coverage as a one-decimal percentage.
func (f CoverageFile) PercentText() string {
	if f.LinesTotal == 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", float64(f.LinesCovered)*100/float64(f.LinesTotal))
}

// CoveredLine reports whether path/line is present in the report and covered.
func (c *CoverageSummary) CoveredLine(path string, line int) (covered, ok bool) {
	if c == nil {
		return false, false
	}
	for _, f := range c.Files {
		if f.Path != path {
			continue
		}
		for _, r := range f.Ranges {
			if line < r.Start {
				return false, false
			}
			if line <= r.End {
				return r.Covered, true
			}
		}
		return false, false
	}
	return false, false
}

// Coverage returns the parsed coverage of a run's newest attempt, or nil when the
// run published none.
func (s *Store) Coverage(id string) (*CoverageSummary, error) {
	var c CoverageSummary
	err := s.db.QueryRow(`SELECT path, format, oid, size, lines_total, lines_covered, parse_error
		FROM run_coverage WHERE run_id = ?`, id).
		Scan(&c.Path, &c.Format, &c.OID, &c.Size, &c.LinesTotal, &c.LinesCovered, &c.ParseError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	files, err := s.coverageFiles(`SELECT path, lines_total, lines_covered, ranges
		FROM run_coverage_files WHERE run_id = ? ORDER BY path`, id)
	if err != nil {
		return nil, err
	}
	c.Files = files
	return &c, nil
}

// AttemptCoverage returns the parsed coverage for one attempt, or nil.
func (s *Store) AttemptCoverage(id string, attempt int) (*CoverageSummary, error) {
	var c CoverageSummary
	err := s.db.QueryRow(`SELECT path, format, oid, size, lines_total, lines_covered, parse_error
		FROM run_attempt_coverage WHERE run_id = ? AND attempt = ?`, id, attempt).
		Scan(&c.Path, &c.Format, &c.OID, &c.Size, &c.LinesTotal, &c.LinesCovered, &c.ParseError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	files, err := s.coverageFiles(`SELECT path, lines_total, lines_covered, ranges
		FROM run_attempt_coverage_files WHERE run_id = ? AND attempt = ? ORDER BY path`, id, attempt)
	if err != nil {
		return nil, err
	}
	c.Files = files
	return &c, nil
}

func (s *Store) coverageFiles(query string, args ...any) ([]CoverageFile, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CoverageFile
	for rows.Next() {
		var f CoverageFile
		var ranges string
		if err := rows.Scan(&f.Path, &f.LinesTotal, &f.LinesCovered, &ranges); err != nil {
			return nil, err
		}
		if ranges != "" {
			if err := json.Unmarshal([]byte(ranges), &f.Ranges); err != nil {
				return nil, fmt.Errorf("runs: coverage file %s: bad ranges: %w", f.Path, err)
			}
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) attemptCoverageRef(id string, attempt int) (*CoverageRef, error) {
	var ref CoverageRef
	err := s.db.QueryRow(`SELECT path, format, oid, size FROM run_attempt_coverage
		WHERE run_id = ? AND attempt = ?`, id, attempt).
		Scan(&ref.Path, &ref.Format, &ref.OID, &ref.Size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

// CoverageOIDs names every raw coverage object a run attempt points at, per
// repository, for the sweep. It mirrors ArtifactOIDs because a coverage report is
// not reachable from a git ref either.
func (s *Store) CoverageOIDs() (map[string][]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT r.repo, c.oid FROM run_attempt_coverage c
		JOIN runs r ON r.id = c.run_id WHERE c.oid <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var repo, oid string
		if err := rows.Scan(&repo, &oid); err != nil {
			return nil, err
		}
		out[repo] = append(out[repo], oid)
	}
	return out, rows.Err()
}

// writeCoverage stores one attempt's parsed coverage and mirrors it as the run's
// newest summary. A nil ref removes any previous mirror for the run.
func writeCoverage(tx *sql.Tx, id string, attempt int, ref *CoverageRef, res *CoverageResult) error {
	if _, err := tx.Exec(`DELETE FROM run_attempt_coverage WHERE run_id = ? AND attempt = ?`, id, attempt); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM run_attempt_coverage_files WHERE run_id = ? AND attempt = ?`, id, attempt); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM run_coverage WHERE run_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM run_coverage_files WHERE run_id = ?`, id); err != nil {
		return err
	}
	if ref == nil {
		return nil
	}
	var summary CoverageSummary
	summary.Path, summary.Format, summary.OID, summary.Size = ref.Path, ref.Format, ref.OID, ref.Size
	if res != nil {
		summary.ParseError = res.Err
		if res.Report != nil {
			summary.LinesTotal = res.Report.LinesTotal
			summary.LinesCovered = res.Report.LinesCovered
			for _, f := range res.Report.Files {
				summary.Files = append(summary.Files, CoverageFile{
					Path: f.Path, LinesTotal: f.LinesTotal, LinesCovered: f.LinesCovered, Ranges: f.Ranges,
				})
			}
		}
	} else {
		summary.ParseError = "the report was not parsed"
	}
	if _, err := tx.Exec(`INSERT INTO run_attempt_coverage
		(run_id, attempt, path, format, oid, size, lines_total, lines_covered, parse_error)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		id, attempt, summary.Path, summary.Format, summary.OID, summary.Size,
		summary.LinesTotal, summary.LinesCovered, summary.ParseError); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO run_coverage
		(run_id, attempt, path, format, oid, size, lines_total, lines_covered, parse_error)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		id, attempt, summary.Path, summary.Format, summary.OID, summary.Size,
		summary.LinesTotal, summary.LinesCovered, summary.ParseError); err != nil {
		return err
	}
	for _, f := range summary.Files {
		ranges, err := json.Marshal(f.Ranges)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO run_attempt_coverage_files
			(run_id, attempt, path, lines_total, lines_covered, ranges) VALUES (?,?,?,?,?,?)`,
			id, attempt, f.Path, f.LinesTotal, f.LinesCovered, string(ranges)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO run_coverage_files
			(run_id, path, lines_total, lines_covered, ranges) VALUES (?,?,?,?,?)`,
			id, f.Path, f.LinesTotal, f.LinesCovered, string(ranges)); err != nil {
			return err
		}
	}
	return nil
}
