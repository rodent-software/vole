package coverage

import (
	"strings"
	"testing"
)

func TestParseGoCoverprofile(t *testing.T) {
	raw := strings.Join([]string{
		"rodent.software/vole/ci/a.go:1.1,2.10 2 1",
		"rodent.software/vole/ci/a.go:4.1,5.2 1 0",
		"rodent.software/vole/ci/b.go:10.1,10.8 1 3",
		"b.go:1.1,1.2 1 2",
	}, "\n")
	rep, err := Parse(FormatGo, strings.NewReader(raw), Options{ModulePath: "rodent.software/vole"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.LinesTotal != 6 || rep.LinesCovered != 4 {
		t.Fatalf("totals = %d/%d, want 4/6", rep.LinesCovered, rep.LinesTotal)
	}
	byPath := map[string]File{}
	for _, f := range rep.Files {
		byPath[f.Path] = f
	}
	if _, ok := byPath["ci/a.go"]; !ok {
		t.Fatalf("module path was not stripped: %+v", rep.Files)
	}
	a := byPath["ci/a.go"]
	if len(a.Ranges) != 2 || a.Ranges[0].Start != 1 || a.Ranges[0].End != 2 || !a.Ranges[0].Covered ||
		a.Ranges[1].Start != 4 || a.Ranges[1].End != 5 || a.Ranges[1].Covered {
		t.Fatalf("ranges = %+v", a.Ranges)
	}
	if b := byPath["b.go"]; b.LinesTotal != 1 || b.LinesCovered != 1 {
		t.Fatalf("b.go = %+v", b)
	}
}

func TestParseLCOV(t *testing.T) {
	raw := `TN:
SF:./pkg/a.go
DA:1,1
DA:2,0
DA:3,2
end_of_record
SF:/outside/b.go
DA:1,1
end_of_record
SF:pkg/c.go
DA:5,0
end_of_record
`
	rep, err := Parse(FormatLCOV, strings.NewReader(raw), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.LinesTotal != 4 || rep.LinesCovered != 2 {
		t.Fatalf("totals = %d/%d, want 2/4", rep.LinesCovered, rep.LinesTotal)
	}
	if len(rep.Files) != 2 || rep.Files[0].Path != "pkg/a.go" || rep.Files[1].Path != "pkg/c.go" {
		t.Fatalf("files = %+v", rep.Files)
	}
	covered, ok := rep.Files[0].CoveredLine(1)
	if !ok || !covered {
		t.Fatalf("line 1 = %v %v", covered, ok)
	}
	covered, ok = rep.Files[0].CoveredLine(4)
	if ok {
		t.Fatalf("line 4 unexpectedly reported as %v", covered)
	}
}

func TestParseCobertura(t *testing.T) {
	raw := `<?xml version="1.0"?>
<coverage>
  <packages><package name="p"><classes>
    <class name="A" filename="src/a.go">
      <lines><line number="1" hits="1"/><line number="2" hits="0"/></lines>
    </class>
  </classes></package></packages>
</coverage>`
	rep, err := Parse(FormatCobertura, strings.NewReader(raw), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Files) != 1 || rep.Files[0].Path != "src/a.go" || rep.LinesTotal != 2 || rep.LinesCovered != 1 {
		t.Fatalf("report = %+v", rep)
	}
}

func TestParseRejectsMalformedAndOversized(t *testing.T) {
	for _, tc := range []struct {
		format string
		raw    string
	}{
		{FormatGo, "not a profile\n"},
		{FormatGo, "a.go:1.1,0.1 1 1\n"},
		{FormatGo, "a.go:1.1,2.1 1 -1\n"},
		{FormatLCOV, "DA:1,1\n"},
		{FormatLCOV, "SF:a.go\nDA:x,1\n"},
		{FormatCobertura, `<coverage><class filename="a.go"><line number='x' hits='1'/></class></coverage>`},
		{"unknown", ""},
	} {
		if _, err := Parse(tc.format, strings.NewReader(tc.raw), Options{}); err == nil {
			t.Errorf("%s %q was accepted", tc.format, tc.raw)
		}
	}
	huge := strings.Repeat("x", MaxReportBytes+1)
	if _, err := Parse(FormatLCOV, strings.NewReader(huge), Options{}); err == nil {
		t.Fatal("an oversized report was accepted")
	}
}

func TestCoveragePathValidation(t *testing.T) {
	for _, p := range []string{"coverage.out", "reports/coverage.lcov", "dist/cov.xml"} {
		if err := ValidatePath(p); err != nil {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, p := range []string{"", "/tmp/x", "../x", "dist/*", "dist/", ".", "a\\b"} {
		if err := ValidatePath(p); err == nil {
			t.Errorf("%q was accepted", p)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(FormatGo, []byte("a.go:1.1,1.2 1 1\n"))
	f.Add(FormatLCOV, []byte("SF:a.go\nDA:1,1\nend_of_record\n"))
	f.Add(FormatCobertura, []byte("<coverage><class filename=\"a.go\"><line number=\"1\" hits=\"1\"/></class></coverage>"))
	f.Fuzz(func(t *testing.T, format string, data []byte) {
		if !ValidFormat(format) {
			return
		}
		_, _ = Parse(format, strings.NewReader(string(data)), Options{ModulePath: "example.com/m"})
	})
}
