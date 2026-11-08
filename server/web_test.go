package server_test

// The web has to be enough to review a change: a commit page with the
// patch it introduced, and a change request that shows what would land.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitPageShowsThePatch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	work := workRepo(t, map[string]string{"readme.md": "v1 line\nkeep me\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial push: %s", errs)
	}
	if err := os.WriteFile(filepath.Join(work, "readme.md"), []byte("v2 line\nkeep me\nbrand new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatalf("add: %s", errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "change the readme"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("second push: %s", errs)
	}
	sha := mustSHA(t, work)

	code, body := f.get("/r/" + f.repo + "/commit/" + sha)
	if code != 200 {
		t.Fatalf("commit page = %d", code)
	}
	for _, want := range []string{"change the readme", "readme.md", "v2 line", "v1 line", "brand new"} {
		if !strings.Contains(body, want) {
			t.Fatalf("commit page does not show %q:\n%s", want, body)
		}
	}
	// Added and removed lines are marked as such, not just printed: the colour
	// and the numbering both hang off these classes. Each diff also names its
	// language and the side each line belongs to, so the worker can highlight the
	// old and new streams without letting one colour the other.
	for _, want := range []string{
		`class="add"`, `class="del"`,
		`data-highlight="markdown"`, `data-highlight-side="old"`, `data-highlight-side="new"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("commit page has no %s marker:\n%s", want, body)
		}
	}
	// The subject links back from the commit list, so the page is reachable by
	// clicking rather than by knowing a sha.
	if code, body := f.get("/r/" + f.repo + "/commits/main"); code != 200 || !strings.Contains(body, "/commit/"+sha) {
		t.Fatalf("commits page does not link to the commit (%d)", code)
	}
	// A sha that does not exist is a 404, not a 500.
	if code, _ := f.get("/r/" + f.repo + "/commit/deadbeefdeadbeef"); code != 404 {
		t.Fatalf("unknown commit = %d, want 404", code)
	}
}

func TestRequestPageShowsWhatWouldLand(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}

	feature, head := f.cloneWithChange(t, map[string]string{
		"readme.md":      "v1\nfeature line\n",
		"docs/nested.md": "nested in a folder\n",
	}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestFile("main", head, "keenan", "why this change\n"),
	}, "request"); err != nil {
		t.Fatalf("request push: %v", err)
	}

	code, body := f.get("/r/" + f.repo + "/changes/" + reqID)
	if code != 200 {
		t.Fatalf("request page = %d", code)
	}
	for _, want := range []string{"Land the feature", "why this change", "Changes", "View changes"} {
		if !strings.Contains(body, want) {
			t.Fatalf("request page does not show %q:\n%s", want, body)
		}
	}

	code, body = f.get("/r/" + f.repo + "/changes/" + reqID + "/files")
	if code != 200 {
		t.Fatalf("request files page = %d", code)
	}
	for _, want := range []string{"readme.md", "docs/nested.md", `id="review-tree"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("request files page does not show %q:\n%s", want, body)
		}
	}
	// The tree opens every folder: a changed file nested in one is part of the
	// review index, so it should not need unfolding to be found. Clicking still
	// collapses the folder in the browser.
	if !strings.Contains(body, `data-path="docs" open`) || !strings.Contains(body, "nested in a folder") {
		t.Fatalf("the review tree hid a file in a collapsed folder:\n%s", body)
	}
	// The Files tab is the approval surface, so it must not need a clone.
	if strings.Contains(body, "No changes, or the head is not reachable") {
		t.Fatalf("request files page found no diff for a branch with a change:\n%s", body)
	}
	// Each file is a review of its own: the top of the list is selected by default,
	// and any other row opens the same surface.
	code, body = f.get("/r/" + f.repo + "/changes/" + reqID + "/files/readme.md")
	if code != 200 {
		t.Fatalf("request file page = %d", code)
	}
	for _, want := range []string{"feature line", `class="add"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("the readme review does not show %q:\n%s", want, body)
		}
	}
}

// TestMergedRequestStillShowsWhatLanded: landing moves the base to include the head,
// so the three-dot review of an open request becomes empty — the merge base of the
// base and the head is the head itself. The record of the base tip is what keeps the
// change readable afterwards, on both the request page and the Files tab.
func TestMergedRequestStillShowsWhatLanded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	baseTip, _, err := runGit(t, base, "rev-parse", "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	feature, head := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature line\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestFile("main", head, "keenan", "why this change\n"),
	}, "request"); err != nil {
		t.Fatalf("request push: %v", err)
	}
	if _, errs, err := f.cli(feature, "change", "merge", reqID); err != nil {
		t.Fatalf("merge: %v\n%s", err, errs)
	}

	// The landing names where the branch started from, in the same commit that says
	// it landed.
	record, _, err := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"show", "refs/heads/vole:changes/"+reqID+"/change.md")
	if err != nil {
		t.Fatalf("read the record: %v", err)
	}
	for _, want := range []string{"state: merged", "merged_base: " + strings.TrimSpace(baseTip)} {
		if !strings.Contains(record, want) {
			t.Fatalf("the merged record is missing %q:\n%s", want, record)
		}
	}

	code, body := f.get("/r/" + f.repo + "/changes/" + reqID)
	if code != 200 {
		t.Fatalf("merged request page = %d", code)
	}
	for _, want := range []string{"1 file(s) changed", "View changes", "merged into <code>main</code> at"} {
		if !strings.Contains(body, want) {
			t.Fatalf("merged request page does not show %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "1 file(s) changed · merged into") {
		t.Fatalf("the changes panel repeats the merged target the header already gives:\n%s", body)
	}
	code, body = f.get("/r/" + f.repo + "/changes/" + reqID + "/files")
	if code != 200 {
		t.Fatalf("merged request files page = %d", code)
	}
	for _, want := range []string{"readme.md", "feature line", `class="add"`, `id="review-tree"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("merged request files page does not show %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "No changes, or the head is not reachable") ||
		strings.Contains(body, "Already merged into main.") {
		t.Fatalf("a merged request with a recorded base hid its change:\n%s", body)
	}
}

// TestRequestRecordsTheBranchItCameFrom: a request names the exact commit under
// review, and the page shows the commit. The branch it was opened from is worth
// showing too — it is how people find and fetch the change — as long as the page
// says so when the branch has moved past that commit. A request opened from a bare
// commit records no branch, and one written before the field existed still loads.
func TestRequestRecordsTheBranchItCameFrom(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, head := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature line\n"}, "feature")
	// The clone works on the default branch; name the pushed branch locally too, so
	// --head can name a branch the way a contributor would.
	if _, errs, err := runGit(t, feature, "branch", "feature"); err != nil {
		t.Fatalf("branch: %s", errs)
	}
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	out, errs, err := f.cli(feature, "change", "new", "--title", "Land the feature",
		"--base", "main", "--head", "feature", "-m", "why this change")
	if err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}
	id := strings.Fields(out)[0]
	recordPath := "refs/heads/vole:changes/" + id + "/change.md"
	record, _, err := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"), "show", recordPath)
	if err != nil {
		t.Fatalf("read the request: %v", err)
	}
	for _, want := range []string{"head: " + head, "head_ref: feature"} {
		if !strings.Contains(record, want) {
			t.Fatalf("the request is missing %q:\n%s", want, record)
		}
	}

	code, body := f.get("/r/" + f.repo + "/changes/" + id)
	if code != 200 {
		t.Fatalf("request page = %d", code)
	}
	if !strings.Contains(body, ">feature</code>") {
		t.Fatalf("the request page does not name the branch it came from:\n%s", body)
	}
	_, body = f.get("/r/" + f.repo + "/changes")
	if !strings.Contains(body, ">feature</code>") {
		t.Fatalf("the request list does not name the branch it came from:\n%s", body)
	}
	out, _, err = f.cli(feature, "change", "show", id)
	if err != nil {
		t.Fatalf("change show: %v", err)
	}
	if !strings.Contains(out, "branch:  feature") {
		t.Fatalf("change show does not name the branch:\n%s", out)
	}

	// A push to the followed branch moves the request with it: the page shows the
	// new tip as what would land, not the old one with a "branch moved" note.
	if err := os.WriteFile(filepath.Join(feature, "readme.md"), []byte("v1\nfeature line\nand more\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, feature, "commit", "-qam", "fixup"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("fixup push: %s", errs)
	}
	second, _, err := runGit(t, feature, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	second = strings.TrimSpace(second)
	if second == head {
		t.Fatalf("the fixup did not create a new tip")
	}
	record, _, err = runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"show", "refs/heads/vole:changes/"+id+"/change.md")
	if err != nil {
		t.Fatalf("read the followed request: %v", err)
	}
	if !strings.Contains(record, "head: "+second) {
		t.Fatalf("the request did not follow the branch to %s:\n%s", second, record)
	}
	_, body = f.get("/r/" + f.repo + "/changes/" + id)
	if !strings.Contains(body, "/commit/"+second) {
		t.Fatalf("the page does not show the followed tip %s:\n%s", second, body)
	}

	// A branch that is gone is still the branch the request follows, and the page
	// says so instead of dropping the name; the last tip it saw stays the head.
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), ":refs/heads/feature"); err != nil {
		t.Fatalf("delete branch: %s", errs)
	}
	_, body = f.get("/r/" + f.repo + "/changes/" + id)
	if !strings.Contains(body, "branch deleted") || !strings.Contains(body, ">feature</code>") ||
		!strings.Contains(body, "/commit/"+second) {
		t.Fatalf("a deleted branch is not labelled, or its last head is gone:\n%s", body)
	}

	// A raw commit is a head with no branch behind it.
	out, errs, err = f.cli(feature, "change", "new", "--title", "From a commit",
		"--base", "main", "--head", head, "-m", "why this change")
	if err != nil {
		t.Fatalf("change new from a commit: %v\n%s", err, errs)
	}
	commitID := strings.Fields(out)[0]
	record, _, err = runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"show", "refs/heads/vole:changes/"+commitID+"/change.md")
	if err != nil {
		t.Fatalf("read the commit request: %v", err)
	}
	if strings.Contains(record, "head_ref:") {
		t.Fatalf("a request opened from a bare commit recorded a branch:\n%s", record)
	}
}

// TestCommitPageEscapesFileContent matters because the web renders other people's
// commits: a diff that executes a tag is an XSS, not a syntax error.
func TestCommitPageEscapesFileContent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"evil.html": "safe\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("first push: %s", errs)
	}
	if err := os.WriteFile(filepath.Join(work, "evil.html"), []byte("<script>alert(1)</script>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatal(errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "add a tag"); err != nil {
		t.Fatal(errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	_, body := f.get("/r/" + f.repo + "/commit/" + mustSHA(t, work))
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("the diff put live markup into the page:\n%s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("the diff does not show the line escaped:\n%s", body)
	}
}

// TestReadmeIsTheProjectOverview: the project page has the README, while the
// chronological feed has its own tab.
func TestReadmeIsTheProjectOverview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"README.md": "# Demo project\n\nHow to run it.\n",
		"main.go":   "package main\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	code, body := f.get("/r/" + f.repo)
	if code != 200 {
		t.Fatalf("overview page = %d", code)
	}
	if !strings.Contains(body, "<h1>Demo project</h1>") || !strings.Contains(body, "How to run it.") {
		t.Fatalf("README was not rendered on the overview page:\n%s", body)
	}
	// The feed has its own tab, and the code tab still renders the README too.
	if code, feed := f.get("/r/" + f.repo + "/activity"); code != 200 || !strings.Contains(feed, "Activity") {
		t.Fatalf("repo activity page = %d", code)
	}
	if code, codePage := f.get("/r/" + f.repo + "/code"); code != 200 || !strings.Contains(codePage, "Demo project") {
		t.Fatalf("code page = %d", code)
	}
	// Markdown opens as source like any other file; rendering is an explicit
	// preview choice, not the default.
	if code, body := f.get("/r/" + f.repo + "/blob/main/README.md"); code != 200 ||
		!strings.Contains(body, `data-highlight="markdown"`) || strings.Contains(body, "<h1>Demo project</h1>") {
		t.Fatalf("markdown source blob = %d:\n%s", code, body)
	}
	if code, body := f.get("/r/" + f.repo + "/blob/main/README.md?preview=1"); code != 200 ||
		!strings.Contains(body, "<h1>Demo project</h1>") {
		t.Fatalf("markdown preview blob = %d:\n%s", code, body)
	}
	// The blob names its language and the browser colours it, so the server sends
	// no token spans; what matters is that it is code, not rendered markdown.
	if code, body := f.get("/r/" + f.repo + "/blob/main/main.go"); code != 200 ||
		!strings.Contains(body, `data-highlight="go"`) || !strings.Contains(body, "package main") ||
		strings.Contains(body, `class="token`) {
		t.Fatalf("source blob = %d", code)
	}
}

// TestReadmeIsSanitised: a README is pushed content, so it crosses the same
// boundary as an issue body.
func TestReadmeIsSanitised(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"README.md": "# hi\n\n<script>alert(1)</script>\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	_, body := f.get("/r/" + f.repo)
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("rendered README executed a tag:\n%s", body)
	}
}

// TestReadmeRelativeLinksOpenTheFileTheyName is the bug this fixes: a relative
// link in a README resolves against the page it is rendered on, so `/r/demo` sent
// `docs/guide.md` to `/r/demo/docs/guide.md`. It has to resolve against the
// document instead, on both surfaces that render the README, and a document in a
// subdirectory has to resolve its own links the same way.
func TestReadmeRelativeLinksOpenTheFileTheyName(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"README.md": "# Demo\n\n" +
			"[guide](docs/guide.md) [terms](LICENSE) [workflow](.vole/workflows/verify.yaml)\n\n" +
			"[site](https://example.com/x) [top](#demo) [dir](docs/)\n\n" +
			"![shot](img/shot.png)\n",
		"docs/guide.md": "# Guide\n\n[back](../README.md) ![local](shot.png)\n",
		"LICENSE":       "terms\n",
		"img/shot.png":  "not really a png\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	want := []string{
		`href="/r/demo/blob/main/docs/guide.md?preview=1"`,
		`href="/r/demo/blob/main/LICENSE"`,
		`href="/r/demo/blob/main/.vole/workflows/verify.yaml"`,
		`href="/r/demo/tree/main/docs"`,
		`href="https://example.com/x"`,
		`href="#demo"`,
		`src="/r/demo/raw/main/img/shot.png"`,
	}
	for _, page := range []string{"/r/" + f.repo, "/r/" + f.repo + "/code"} {
		code, body := f.get(page)
		if code != 200 {
			t.Fatalf("%s = %d", page, code)
		}
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Fatalf("%s does not contain %s:\n%s", page, w, body)
			}
		}
	}

	// A document below the root resolves against its own directory.
	code, body := f.get("/r/" + f.repo + "/blob/main/docs/guide.md?preview=1")
	if code != 200 {
		t.Fatalf("guide preview = %d", code)
	}
	for _, w := range []string{
		`href="/r/demo/blob/main/README.md?preview=1"`,
		`src="/r/demo/raw/main/docs/shot.png"`,
	} {
		if !strings.Contains(body, w) {
			t.Fatalf("guide preview does not contain %s:\n%s", w, body)
		}
	}

	// The source view shows the file's bytes, so the link stays as it was written
	// there rather than becoming the URL the preview would use.
	if _, body := f.get("/r/" + f.repo + "/blob/main/README.md"); !strings.Contains(body, "docs/guide.md") ||
		strings.Contains(body, `href="/r/demo/blob/main/docs/guide.md?preview=1"`) {
		t.Fatalf("the source view is not the file as written:\n%s", body)
	}
}

// TestChangeListFiltersMergedRequests: merged is its own state, not a synonym for
// closed. The page offers a filter and a count for it, and the Closed filter does
// not quietly include landings.
func TestChangeListFiltersMergedRequests(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, head := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature line\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	const (
		openID   = "01M5JR2JK29KKMAA1T9MDNTR02"
		mergedID = "01M5JR2JK29KKMAA1T9MDNTR03"
	)
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + openID + "/change.md":   requestFileTitled("Still open", "main", head, "keenan", "open body\n"),
		"changes/" + mergedID + "/change.md": requestFileTitled("Already landed", "main", head, "keenan", "merged body\n"),
	}, "requests"); err != nil {
		t.Fatalf("requests push: %v", err)
	}
	if _, errs, err := f.cli(feature, "change", "merge", mergedID); err != nil {
		t.Fatalf("merge: %v\n%s", err, errs)
	}

	code, body := f.get("/r/" + f.repo + "/changes?state=merged")
	if code != 200 {
		t.Fatalf("merged list = %d", code)
	}
	if !strings.Contains(body, "Already landed") || strings.Contains(body, "Still open") {
		t.Fatalf("the Merged filter did not narrow to merged requests:\n%s", body)
	}
	if !strings.Contains(body, `class="row-status merged"`) {
		t.Fatalf("the merged row has no merged status mark:\n%s", body)
	}
	for _, want := range []string{
		`>Merged <span class="chip-count">1</span>`,
		`>Open <span class="chip-count">1</span>`,
		`>Closed <span class="chip-count">0</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the change list does not show %q:\n%s", want, body)
		}
	}

	// Closed means closed, not "no longer open": a landing is reachable through
	// its own filter and is not counted twice.
	code, body = f.get("/r/" + f.repo + "/changes?state=closed")
	if code != 200 {
		t.Fatalf("closed list = %d", code)
	}
	if strings.Contains(body, "Already landed") {
		t.Fatalf("the Closed filter included a merged request:\n%s", body)
	}
}
