package server_test

// A raw download is the route a range request is for: resuming a download,
// previewing a large asset, or seeking in a file. These tests hold the contract:
// a range gets exactly its bytes with 206, a bad range is refused with 416, and
// a header the server does not implement still gets the whole file.

import (
	"io"
	"net/http"
	"strconv"
	"testing"
)

func TestRawAnswersByteRanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	const body = "0123456789abcdefghij" // 20 bytes
	work := workRepo(t, map[string]string{"data.txt": body})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	get := func(rangeHeader string) (int, string, http.Header) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, f.http.URL+"/r/"+f.repo+"/raw/main/data.txt", nil)
		if err != nil {
			t.Fatal(err)
		}
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got), resp.Header
	}

	code, got, h := get("")
	if code != http.StatusOK || got != body {
		t.Fatalf("no range: %d %q, want 200 %q", code, got, body)
	}
	if h.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("Accept-Ranges = %q, want bytes", h.Get("Accept-Ranges"))
	}
	if h.Get("Content-Length") != "20" {
		t.Fatalf("Content-Length = %q, want 20", h.Get("Content-Length"))
	}

	cases := []struct {
		name, header, wantBody, wantRange string
	}{
		{"prefix", "bytes=0-9", "0123456789", "bytes 0-9/20"},
		{"middle", "bytes=5-9", "56789", "bytes 5-9/20"},
		{"open ended", "bytes=15-", "fghij", "bytes 15-19/20"},
		{"end past the file", "bytes=15-99", "fghij", "bytes 15-19/20"},
		{"suffix", "bytes=-5", "fghij", "bytes 15-19/20"},
		{"suffix larger than the file", "bytes=-99", body, "bytes 0-19/20"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, got, h := get(c.header)
			if code != http.StatusPartialContent {
				t.Fatalf("%s: status %d, want 206", c.header, code)
			}
			if got != c.wantBody {
				t.Fatalf("%s: body %q, want %q", c.header, got, c.wantBody)
			}
			if h.Get("Content-Range") != c.wantRange {
				t.Fatalf("%s: Content-Range = %q, want %q", c.header, h.Get("Content-Range"), c.wantRange)
			}
			if h.Get("Content-Length") != strconv.Itoa(len(c.wantBody)) {
				t.Fatalf("%s: Content-Length = %q, want %d", c.header, h.Get("Content-Length"), len(c.wantBody))
			}
		})
	}

	code, got, h = get("bytes=20-")
	if code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("range past the end: status %d, want 416", code)
	}
	if h.Get("Content-Range") != "bytes */20" {
		t.Fatalf("Content-Range = %q, want bytes */20", h.Get("Content-Range"))
	}
	if got != "" {
		t.Fatalf("416 body = %q, want empty", got)
	}

	// A header the server does not implement is not an error: RFC 9110 allows
	// answering with the whole representation.
	for _, header := range []string{"bytes=0-1,3-4", "bytes=abc", "bytes=5-3", "items=0-1"} {
		code, got, _ := get(header)
		if code != http.StatusOK || got != body {
			t.Fatalf("%q: %d %q, want 200 and the whole file", header, code, got)
		}
	}
}
