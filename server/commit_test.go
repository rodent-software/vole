package server_test

// A commit is reviewed one file at a time. The page lists what the commit touched
// and renders the diff of the file that is open, so a commit over a hundred files
// costs one patch rather than a hundred.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitPageOpensOneFileAtATime(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	work := workRepo(t, map[string]string{
		"readme.md": "v1 line\n",
		"keep.txt":  "keep\n",
		"old.txt":   "moved\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial push: %s", errs)
	}
	// One commit that adds, modifies, deletes and renames, so the tree has more
	// than one shape of row and more than one directory.
	if err := os.WriteFile(filepath.Join(work, "readme.md"), []byte("v1 line\nv2 line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "docs", "guide.md"), []byte("a guide\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(work, "keep.txt")); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "mv", "old.txt", "new.txt"); err != nil {
		t.Fatalf("mv: %s", errs)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatalf("add: %s", errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "broad change"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("second push: %s", errs)
	}
	sha := mustSHA(t, work)
	commitURL := "/r/" + f.repo + "/commit/" + sha

	// The commit page is the tree beside one file's diff, not every diff at once.
	code, page := f.get(commitURL)
	if code != 200 {
		t.Fatalf("commit page = %d", code)
	}
	for _, want := range []string{
		`id="review-tree"`, `id="review-main"`,
		`data-status="M"`, `data-status="A"`, `data-status="D"`, `data-status="R"`,
		commitURL + "/readme.md", commitURL + "/docs/guide.md", commitURL + "/new.txt",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("commit page has no %q:\n%s", want, page)
		}
	}
	// Only one patch reaches the page. The first file opens, and the rest are rows
	// in the tree rather than rendered diffs.
	if n := strings.Count(page, `<section class="diff"`); n != 1 {
		t.Fatalf("the page rendered %d diffs, want 1:\n%s", n, page)
	}
	if !strings.Contains(page, "a guide") {
		t.Fatalf("the first changed file did not open:\n%s", page)
	}
	// The name and the counts share one row, name on the left and counts on the
	// right, with no second summary line above them.
	stat := strings.Index(page, `class="diffstat"`)
	if stat < 0 {
		t.Fatalf("the diff header has no counts row:\n%s", page)
	}
	if strings.Contains(page, `class="diffsum"`) {
		t.Fatalf("a single-file pane still renders a separate summary line:\n%s", page)
	}
	if name := strings.Index(page, `class="path"`); name < 0 || name > stat {
		t.Fatalf("the file name is not to the left of its counts:\n%s", page)
	}
	row := page[stat:]
	if end := strings.Index(row, "</h3>"); end < 0 || !strings.Contains(row[:end], `<span class="adds">+1</span>`) {
		t.Fatalf("the header row does not hold the file's counts:\n%s", page)
	}
	for _, unwanted := range []string{"v2 line", "moved"} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("the page rendered another file's diff (%q):\n%s", unwanted, page)
		}
	}

	// A deep link opens that file instead of the first one.
	code, page = f.get(commitURL + "/readme.md")
	if code != 200 {
		t.Fatalf("deep link = %d", code)
	}
	if !strings.Contains(page, "v2 line") || !strings.Contains(page, `data-path="readme.md"`) ||
		strings.Contains(page, "a guide") {
		t.Fatalf("the deep link did not open readme.md alone:\n%s", page)
	}

	// A renamed file keeps both of its paths: the diff is a rename, not a new file.
	_, page = f.get(commitURL + "/new.txt")
	if !strings.Contains(page, "old.txt → new.txt") {
		t.Fatalf("the renamed file's diff does not name both paths:\n%s", page)
	}

	// A tree click returns only the pane it replaces.
	resp, piece := f.htmxGet(t, commitURL+"/docs/guide.md", "")
	if resp.StatusCode != 200 || strings.Contains(piece, "<!doctype html>") ||
		!strings.Contains(piece, `id="review-main"`) || !strings.Contains(piece, "a guide") ||
		strings.Contains(piece, `id="review-tree"`) {
		t.Fatalf("commit fragment = %d:\n%s", resp.StatusCode, piece)
	}

	// A path the commit did not touch is a 404, not an empty pane.
	if code, _ := f.get(commitURL + "/not-there.txt"); code != 404 {
		t.Fatalf("untouched path = %d, want 404", code)
	}
}

// TestCommitPageShowsADeletedFile: a deletion has one path and no new one, and
// asking git for both sides used to fail the page outright — the file could not
// be reviewed at all.
func TestCommitPageShowsADeletedFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	work := workRepo(t, map[string]string{"gone.txt": "first line\nsecond line\n", "keep.txt": "keep\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "rm", "-q", "gone.txt"); err != nil {
		t.Fatalf("rm: %s", errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "drop gone.txt"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	commitURL := "/r/" + f.repo + "/commit/" + mustSHA(t, work)

	code, page := f.get(commitURL)
	if code != http.StatusOK {
		t.Fatalf("commit page = %d:\n%.2000s", code, page)
	}
	code, page = f.get(commitURL + "/gone.txt")
	if code != http.StatusOK {
		t.Fatalf("deleted file = %d:\n%.2000s", code, page)
	}
	if !strings.Contains(page, `data-highlight-side="old">first line<`) {
		t.Fatalf("the deleted file has no patch:\n%.2000s", page)
	}
	// A deletion is not a rename: the header names the file once, not "x → x".
	if !strings.Contains(page, `<span class="path">gone.txt</span>`) {
		t.Fatalf("the deleted file's header does not name it once:\n%.2000s", page)
	}
}

// TestCommitPageShowsTheWholeOfOneFilesPatch: the page renders one file's patch,
// not the whole commit's, so the file that is open is shown whole. A byte cut
// would hide the end of a large file and, worse, every file named after it.
func TestCommitPageShowsTheWholeOfOneFilesPatch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	// The file is larger than the 512 KiB that used to bound one file's patch,
	// and it ends with a marker the cut would have dropped.
	big := strings.Repeat("x", 513<<10) + "END-OF-BIG-FILE"
	work := workRepo(t, map[string]string{"small.txt": "one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial push: %s", errs)
	}
	if err := os.WriteFile(filepath.Join(work, "big.txt"), []byte(big+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "small.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatalf("add: %s", errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "a big file"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	sha := mustSHA(t, work)
	commitURL := "/r/" + f.repo + "/commit/" + sha

	_, page := f.get(commitURL + "/big.txt")
	if !strings.Contains(page, "END-OF-BIG-FILE") {
		t.Fatalf("the open file's patch is not whole:\n%.2000s", page)
	}
	if strings.Contains(page, "showing the first 512 KiB") {
		t.Fatalf("the file was reported as cut:\n%.2000s", page)
	}
	// The small file is whole too, and the big one did not hide its row.
	_, page = f.get(commitURL + "/small.txt")
	if !strings.Contains(page, `data-highlight-side="new">two<`) {
		t.Fatalf("the small file has no patch:\n%.2000s", page)
	}
	if !strings.Contains(page, commitURL+"/big.txt") {
		t.Fatalf("the big file is missing from the tree:\n%.2000s", page)
	}
}
