// Read-path bounds: a large blob must not cost a request in proportion to its
// size, and a metadata file past the cap must be refused at the push boundary.
package server_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestLargeBlobIsBounded covers every anonymous way a repository blob reaches a
// stranger: the inline viewer, the raw download and the README on the overview.
func TestLargeBlobIsBounded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	// 8 MiB of text is eight times the inline cap and well under the 100 MiB blob
	// a push may carry, so it is a file the forge accepts and must still read
	// cheaply.
	pattern := "0123456789abcdef"
	big := strings.Repeat(pattern, (8<<20)/len(pattern))
	readme := "# big\n\n" + strings.Repeat("a readme line\n", (2<<20)/14)

	work := workRepo(t, map[string]string{
		"big.txt":   big,
		"README.md": readme,
		"small.txt": "small\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\n%s", err, errs)
	}

	// The inline view is a preview: the first MiB, and the file's real size stated
	// rather than the size of the preview.
	code, page := f.get("/r/" + f.repo + "/blob/main/big.txt")
	if code != http.StatusOK {
		t.Fatalf("blob page = %d", code)
	}
	if !strings.Contains(page, "Showing the first 1 MiB") {
		t.Fatalf("blob page did not say it was truncated")
	}
	if !strings.Contains(page, "8.0 MiB") {
		t.Fatalf("blob page did not state the file's size")
	}
	if strings.Contains(page, strings.Repeat(pattern, (3<<20)/len(pattern))) {
		// 1 MiB of the pattern is expected; 3 MiB would mean the page carried the
		// blob and the cap only applied after reading all of it.
		t.Fatalf("blob page carried more than the inline cap")
	}

	// The raw download carries all of it, streamed, with a length the client can
	// trust before the first byte arrives.
	resp, err := http.Get(f.http.URL + "/r/" + f.repo + "/raw/main/big.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw = %d", resp.StatusCode)
	}
	if resp.ContentLength != int64(len(big)) {
		t.Fatalf("raw Content-Length = %d, want %d", resp.ContentLength, len(big))
	}
	n, err := io.Copy(io.Discard, resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(len(big)) {
		t.Fatalf("raw body = %d bytes, want %d", n, len(big))
	}

	// A README past the cap is named and measured instead of rendered: silently
	// dropping it would look like a bug in the forge.
	code, overview := f.get("/r/" + f.repo)
	if code != http.StatusOK {
		t.Fatalf("overview = %d", code)
	}
	if !strings.Contains(overview, "past the 1.0 MiB") {
		t.Fatalf("overview did not explain the oversized README")
	}
	if strings.Contains(overview, "a readme line") {
		t.Fatal("overview rendered a README past the cap")
	}

	// Small files are unaffected.
	if code, body := f.get("/r/" + f.repo + "/blob/main/small.txt"); code != http.StatusOK || !strings.Contains(body, "small") {
		t.Fatalf("small blob = %d", code)
	}
}

// TestOversizedMetadataPushIsRejected is the write-side half of the metadata
// limit: the push is refused with a reason, so nobody discovers the cap by
// breaking their issue list.
func TestOversizedMetadataPushIsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	huge := strings.Repeat("x", 5<<20) // past MaxFileBytes, under max_blob_bytes
	work := f.issuesRepo(t, issueFiles("01M5JR2JK29KKMAA1T9MDNTPBZ", "too big", huge))

	_, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole")
	if err == nil {
		t.Fatal("a 5 MiB issue file was accepted")
	}
	if !strings.Contains(errs, "limit") {
		t.Fatalf("rejection did not name the limit:\n%s", errs)
	}
	if _, _, err := runGit(t, f.cfg.ReposDir()+"/"+f.repo+".git",
		"rev-parse", "--verify", "--quiet", "refs/heads/vole"); err == nil {
		t.Fatal("the rejected push created the metadata branch")
	}
}
