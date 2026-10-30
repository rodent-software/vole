package web

import "testing"

// TestParseByteRange pins the decisions a Range header can ask for: serve a
// part, refuse because it starts past the end, or ignore it and serve the whole
// file. The last case is the one that must not surprise a client: an
// unparsable header is not an error, it is "no range".
func TestParseByteRange(t *testing.T) {
	cases := []struct {
		name          string
		header        string
		size          int64
		start, length int64
		partial       bool
		unsatisfiable bool
	}{
		{name: "no header", size: 20},
		{name: "other unit", header: "items=0-1", size: 20},
		{name: "prefix", header: "bytes=0-9", size: 20, start: 0, length: 10, partial: true},
		{name: "middle", header: "bytes=5-9", size: 20, start: 5, length: 5, partial: true},
		{name: "open ended", header: "bytes=15-", size: 20, start: 15, length: 5, partial: true},
		{name: "end past size", header: "bytes=15-99", size: 20, start: 15, length: 5, partial: true},
		{name: "whole file", header: "bytes=0-", size: 20, start: 0, length: 20, partial: true},
		{name: "suffix", header: "bytes=-5", size: 20, start: 15, length: 5, partial: true},
		{name: "suffix larger than the file", header: "bytes=-99", size: 20, start: 0, length: 20, partial: true},
		{name: "start past the end", header: "bytes=20-", size: 20, unsatisfiable: true},
		{name: "range past the end", header: "bytes=25-30", size: 20, unsatisfiable: true},
		{name: "zero suffix", header: "bytes=-0", size: 20, unsatisfiable: true},
		{name: "empty file", header: "bytes=0-", size: 0, unsatisfiable: true},
		{name: "multiple ranges", header: "bytes=0-1,3-4", size: 20},
		{name: "not a number", header: "bytes=abc", size: 20},
		{name: "reversed", header: "bytes=5-3", size: 20},
		{name: "no dash", header: "bytes=5", size: 20},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			br, partial, unsatisfiable := parseByteRange(c.header, c.size)
			if partial != c.partial || unsatisfiable != c.unsatisfiable {
				t.Fatalf("parseByteRange(%q, %d) = partial %t, unsatisfiable %t; want %t, %t",
					c.header, c.size, partial, unsatisfiable, c.partial, c.unsatisfiable)
			}
			if c.partial && (br.start != c.start || br.length != c.length) {
				t.Fatalf("range = %+v; want start %d length %d", br, c.start, c.length)
			}
		})
	}
}
