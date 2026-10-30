package web

// Byte ranges for a download.
//
// A blob is streamed from git, which cannot seek, so a range is served by
// reading and discarding the bytes before it and copying only the requested
// part. The win is what does not cross the network: a player asking for the
// first few KiB of a 100 MiB asset costs one copy of the skipped bytes on the
// server, not 100 MiB of transfer to the client.

import (
	"strconv"
	"strings"
)

// byteRange is one satisfiable range of a representation.
type byteRange struct {
	start  int64
	length int64
}

// parseByteRange reads a Range header against a representation of size bytes.
//
// It answers one of three ways: a range to serve (partial), a range that cannot
// be satisfied (unsatisfiable), or neither — no header, an unparsable one, or
// more than one range. The last group means "serve the whole file", which
// RFC 9110 allows; answering multiple ranges with a single full response keeps
// the reader honest rather than silently dropping the ones it did not implement.
func parseByteRange(header string, size int64) (br byteRange, partial, unsatisfiable bool) {
	header = strings.TrimSpace(header)
	const prefix = "bytes="
	if !strings.HasPrefix(header, prefix) {
		return byteRange{}, false, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if spec == "" || strings.ContainsRune(spec, ',') {
		return byteRange{}, false, false
	}
	first, last, ok := strings.Cut(spec, "-")
	if !ok {
		return byteRange{}, false, false
	}
	first, last = strings.TrimSpace(first), strings.TrimSpace(last)

	if first == "" {
		// A suffix range: the last n bytes.
		n, ok := parseRangeInt(last)
		if !ok {
			return byteRange{}, false, false
		}
		if n == 0 || size == 0 {
			return byteRange{}, false, true
		}
		if n > size {
			n = size
		}
		return byteRange{start: size - n, length: n}, true, false
	}
	start, ok := parseRangeInt(first)
	if !ok {
		return byteRange{}, false, false
	}
	if start >= size {
		return byteRange{}, false, true
	}
	if last == "" {
		return byteRange{start: start, length: size - start}, true, false
	}
	end, ok := parseRangeInt(last)
	if !ok || end < start {
		return byteRange{}, false, false
	}
	if end >= size {
		end = size - 1
	}
	return byteRange{start: start, length: end - start + 1}, true, false
}

// parseRangeInt reads the digits of one range bound. A sign, a space, or an
// overflow is not a bound, so the header is ignored rather than guessed at.
func parseRangeInt(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}
