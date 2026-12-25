// Package coverage parses the coverage reports a CI job publishes.
//
// The parser is deliberately small and format-specific: it turns each report into
// one canonical line model (a path relative to the checkout plus covered line
// ranges) so the run page, the CLI, and change-request annotations all read the
// same thing. The raw report stays in the object store as the authority; this
// model is derived from it.
package coverage

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"

	"rodent.software/vole/internal/artifactpath"
)

const (
	// FormatGo is the text profile written by `go test -coverprofile`.
	FormatGo = "go-coverprofile"
	// FormatLCOV is the common line-oriented LCOV tracefile.
	FormatLCOV = "lcov"
	// FormatCobertura is the Cobertura XML coverage report.
	FormatCobertura = "cobertura"

	// MaxReportBytes bounds one report read into memory. A report is a report,
	// not an archive: a file bigger than this is either generated with line
	// numbers for an entire checkout or is trying to exhaust the server.
	MaxReportBytes = 32 << 20
	// MaxFiles and MaxLines bound the canonical model a report can build. The byte
	// bound already limits honest reports; these catch a compressed or malformed
	// report that expands into much more than its bytes suggest.
	MaxFiles = 100_000
	MaxLines = 2_000_000
	// MaxLineNumber bounds a line number from a report. A segment numbered far past
	// any real source file is a malformed or hostile report, not a huge file.
	MaxLineNumber = 10_000_000
)

// Options controls how format-native source paths are mapped to checkout paths.
type Options struct {
	// ModulePath is the Go module path (`module rodent.software/vole` in go.mod).
	// Go coverprofiles name source files by import path, so stripping ModulePath
	// turns `rodent.software/vole/ci/workflow.go` into `ci/workflow.go`.
	ModulePath string
	// Prefixes are additional path prefixes to strip, in order, before checking the
	// path against the checkout rule. A CI tool that writes `/workspace/src/a.go`
	// can declare that its build root is `/workspace`.
	Prefixes []string
}

// Report is one parsed coverage report.
type Report struct {
	Format       string
	Files        []File
	LinesTotal   int
	LinesCovered int
}

// File is one source file in a report. Ranges are sorted, non-overlapping, and
// merge adjacent lines with the same covered state.
type File struct {
	Path         string
	Ranges       []Range
	LinesTotal   int
	LinesCovered int
}

// Range is a contiguous run of source lines with one covered state.
type Range struct {
	Start   int  `json:"start"`
	End     int  `json:"end"`
	Covered bool `json:"covered"`
}

// CoveredLine reports whether line is present in the report and covered. A line
// not present in the report returns ok=false: it is not evidence either way.
func (f File) CoveredLine(line int) (covered, ok bool) {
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

// Percent returns the covered percentage rounded to one decimal place. A report
// with no lines returns 0.
func (r Report) Percent() float64 {
	if r.LinesTotal == 0 {
		return 0
	}
	return float64(r.LinesCovered) * 100 / float64(r.LinesTotal)
}

// ValidFormat reports whether format is one of the reports this package parses.
func ValidFormat(format string) bool {
	switch format {
	case FormatGo, FormatLCOV, FormatCobertura:
		return true
	}
	return false
}

// Parse reads one report in the named format. It bounds both the bytes read and
// the model it builds, and normalises every source path to a checkout-relative
// slash path. Paths that cannot be represented in the checkout are skipped: a
// malformed or absolute path in a report should not make the whole test result
// unreadable.
func Parse(format string, r io.Reader, opts Options) (*Report, error) {
	if !ValidFormat(format) {
		return nil, fmt.Errorf("coverage: unknown format %q", format)
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxReportBytes+1))
	if err != nil {
		return nil, fmt.Errorf("coverage: read report: %w", err)
	}
	if len(data) > MaxReportBytes {
		return nil, fmt.Errorf("coverage: report is larger than %d bytes", MaxReportBytes)
	}
	acc := &accumulator{format: format, opts: opts, files: map[string]map[int]bool{}}
	switch format {
	case FormatGo:
		err = acc.parseGo(data)
	case FormatLCOV:
		err = acc.parseLCOV(data)
	case FormatCobertura:
		err = acc.parseCobertura(data)
	}
	if err != nil {
		return nil, err
	}
	return acc.report()
}

// ModulePath reads the module path from the text of a go.mod file. It returns ""
// when the file does not name one, which leaves format-native Go coverprofile paths
// untouched.
func ModulePath(gomod []byte) string {
	for _, line := range strings.Split(string(gomod), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "module ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return ""
		}
		return strings.Trim(fields[1], `"`)
	}
	return ""
}

// ValidatePath reports why p is not a usable coverage report declaration. A
// declaration names one file in the checkout: no globs, no directory, no climb out.
func ValidatePath(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("path is required (a coverage report relative to the checkout, e.g. coverage.out)")
	case len(p) > 256:
		return fmt.Errorf("path is %d bytes, limit 256", len(p))
	case p == ".":
		return fmt.Errorf("%q is the checkout root; name the report file", p)
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("%q must be relative to the checkout", p)
	case strings.Contains("/"+p+"/", "/../") || p == "..":
		return fmt.Errorf("%q climbs out of the checkout", p)
	case strings.HasSuffix(p, "/"):
		return fmt.Errorf("%q has a trailing slash; name the report file", p)
	case strings.ContainsAny(p, "*?["):
		return fmt.Errorf("%q is a glob; coverage names one report file", p)
	}
	if err := artifactpath.Valid(p); err != nil {
		return err
	}
	return nil
}

type accumulator struct {
	format    string
	opts      Options
	files     map[string]map[int]bool
	linesSeen int
}

func (a *accumulator) add(file string, line int, covered bool) error {
	if line < 1 || line > MaxLineNumber {
		return fmt.Errorf("coverage: line %d is outside 1..%d", line, MaxLineNumber)
	}
	lines, ok := a.files[file]
	if !ok {
		if len(a.files) >= MaxFiles {
			return fmt.Errorf("coverage: report names more than %d files", MaxFiles)
		}
		lines = map[int]bool{}
		a.files[file] = lines
	}
	if prev, exists := lines[line]; exists {
		lines[line] = prev || covered
		return nil
	}
	a.linesSeen++
	if a.linesSeen > MaxLines {
		return fmt.Errorf("coverage: report names more than %d lines", MaxLines)
	}
	lines[line] = covered
	return nil
}

func (a *accumulator) normalize(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "file://")
	for _, prefix := range a.opts.Prefixes {
		if prefix == "" {
			continue
		}
		if strings.HasPrefix(raw, prefix) {
			raw = strings.TrimPrefix(raw, prefix)
			break
		}
	}
	if a.opts.ModulePath != "" && strings.HasPrefix(raw, a.opts.ModulePath+"/") {
		raw = strings.TrimPrefix(raw, a.opts.ModulePath+"/")
	}
	raw = strings.TrimPrefix(raw, "./")
	if raw == "" {
		return "", false
	}
	// path.Clean would accept a leading single dot segment; keep that form out of
	// the model, and reject anything that still escapes or is absolute.
	clean := path.Clean(raw)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}
	if err := artifactpath.Valid(clean); err != nil {
		return "", false
	}
	return clean, true
}

func (a *accumulator) parseGo(data []byte) error {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		// The profile uses `file:startLine.startCol,endLine.endCol stmts count`.
		// The filename may contain dots and slashes; split at the last colon before
		// the numeric location so a Windows-style path cannot shift the fields.
		colon := strings.LastIndex(line, ":")
		if colon <= 0 {
			return fmt.Errorf("coverage: malformed Go coverprofile line %q", line)
		}
		name := line[:colon]
		rest := strings.Fields(line[colon+1:])
		if len(rest) != 3 {
			return fmt.Errorf("coverage: malformed Go coverprofile line %q", line)
		}
		span := strings.Split(rest[0], ",")
		if len(span) != 2 {
			return fmt.Errorf("coverage: malformed Go coverprofile line %q", line)
		}
		start, err := parseGoLocation(span[0], true)
		if err != nil {
			return fmt.Errorf("coverage: malformed Go coverprofile line %q: %w", line, err)
		}
		end, err := parseGoLocation(span[1], false)
		if err != nil {
			return fmt.Errorf("coverage: malformed Go coverprofile line %q: %w", line, err)
		}
		if end < start {
			return fmt.Errorf("coverage: malformed Go coverprofile line %q: end before start", line)
		}
		// The statement count is metadata for Go's own tooling; for the canonical
		// line model a block with any execution covers its lines.
		count, err := strconv.ParseInt(rest[2], 10, 64)
		if err != nil || count < 0 {
			return fmt.Errorf("coverage: malformed Go coverprofile line %q: bad count %q", line, rest[2])
		}
		if _, err := strconv.ParseInt(rest[1], 10, 64); err != nil {
			return fmt.Errorf("coverage: malformed Go coverprofile line %q: bad statement count", line)
		}
		file, ok := a.normalize(name)
		if !ok {
			continue
		}
		for l := start; l <= end; l++ {
			if err := a.add(file, l, count > 0); err != nil {
				return err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("coverage: read Go coverprofile: %w", err)
	}
	return nil
}

// parseGoLocation parses one endpoint `line.col` from a Go coverprofile. The
// column is accepted but not used by the line model.
func parseGoLocation(s string, start bool) (int, error) {
	parts := strings.Split(s, ".")
	if len(parts) != 2 {
		return 0, fmt.Errorf("bad location %q", s)
	}
	line, err := strconv.Atoi(parts[0])
	if err != nil || line < 1 {
		return 0, fmt.Errorf("bad line in %q", s)
	}
	if _, err := strconv.Atoi(parts[1]); err != nil {
		return 0, fmt.Errorf("bad column in %q", s)
	}
	return line, nil
}

func (a *accumulator) parseLCOV(data []byte) error {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	cur := ""
	inRecord := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "SF:"):
			file, ok := a.normalize(strings.TrimPrefix(line, "SF:"))
			if ok {
				cur = file
			} else {
				cur = ""
			}
			inRecord = true
		case strings.HasPrefix(line, "DA:"):
			if !inRecord {
				return fmt.Errorf("coverage: LCOV DA line before SF: %q", line)
			}
			if cur == "" {
				continue // a record whose file path was skipped
			}
			parts := strings.Split(strings.TrimPrefix(line, "DA:"), ",")
			if len(parts) < 2 {
				return fmt.Errorf("coverage: malformed LCOV line %q", line)
			}
			number, err := strconv.Atoi(parts[0])
			if err != nil {
				return fmt.Errorf("coverage: malformed LCOV line %q: bad line number", line)
			}
			hits, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil || hits < 0 {
				return fmt.Errorf("coverage: malformed LCOV line %q: bad hit count", line)
			}
			if err := a.add(cur, number, hits > 0); err != nil {
				return err
			}
		case line == "end_of_record":
			cur = ""
			inRecord = false
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("coverage: read LCOV: %w", err)
	}
	return nil
}

func (a *accumulator) parseCobertura(data []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	cur := ""
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("coverage: malformed Cobertura XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "class", "file":
				for _, attr := range t.Attr {
					if attr.Name.Local == "filename" || attr.Name.Local == "path" {
						if file, ok := a.normalize(attr.Value); ok {
							cur = file
						} else {
							cur = ""
						}
						break
					}
				}
			case "line":
				if cur == "" {
					continue
				}
				var number, hits int
				var hasNumber, hasHits bool
				for _, attr := range t.Attr {
					switch attr.Name.Local {
					case "number":
						n, err := strconv.Atoi(attr.Value)
						if err != nil {
							return fmt.Errorf("coverage: bad Cobertura line number %q", attr.Value)
						}
						number, hasNumber = n, true
					case "hits":
						n, err := strconv.Atoi(attr.Value)
						if err != nil || n < 0 {
							return fmt.Errorf("coverage: bad Cobertura hit count %q", attr.Value)
						}
						hits, hasHits = n, true
					}
				}
				if hasNumber && hasHits {
					if err := a.add(cur, number, hits > 0); err != nil {
						return err
					}
				}
			}
		case xml.EndElement:
			if t.Name.Local == "class" || t.Name.Local == "file" {
				cur = ""
			}
		}
	}
}

func (a *accumulator) report() (*Report, error) {
	rep := &Report{Format: a.format}
	paths := make([]string, 0, len(a.files))
	for p := range a.files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		lines := a.files[p]
		if len(lines) == 0 {
			continue
		}
		numbers := make([]int, 0, len(lines))
		for n := range lines {
			numbers = append(numbers, n)
		}
		sort.Ints(numbers)
		f := File{Path: p, LinesTotal: len(numbers)}
		for _, n := range numbers {
			if lines[n] {
				f.LinesCovered++
			}
		}
		// Compress the line map into contiguous ranges. Sorting above makes this one
		// linear pass, and the range form is what the diff view and the DB row use.
		for _, n := range numbers {
			covered := lines[n]
			if len(f.Ranges) > 0 {
				last := &f.Ranges[len(f.Ranges)-1]
				if last.Covered == covered && last.End+1 == n {
					last.End = n
					continue
				}
			}
			f.Ranges = append(f.Ranges, Range{Start: n, End: n, Covered: covered})
		}
		rep.Files = append(rep.Files, f)
		rep.LinesTotal += f.LinesTotal
		rep.LinesCovered += f.LinesCovered
	}
	return rep, nil
}
