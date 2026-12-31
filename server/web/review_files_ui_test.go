package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

func TestReviewFileMarkersMapRenamesAndThreadStates(t *testing.T) {
	t.Parallel()
	files := []diffFile{
		{OldPath: "old/readme.md", NewPath: "new/readme.md"},
		{OldPath: "other.go", NewPath: "other.go"},
	}
	comments := []commentView{
		{Comment: metadata.Comment{ID: "open", Anchor: &metadata.Anchor{Path: "old/readme.md"}}, Finding: true, Current: true},
		{Comment: metadata.Comment{ID: "resolved", Anchor: &metadata.Anchor{Path: "new/readme.md"}}, Finding: true, Resolved: true, Current: true},
		{Comment: metadata.Comment{ID: "note", Anchor: &metadata.Anchor{Path: "new/readme.md"}}, Current: true},
		{Comment: metadata.Comment{ID: "stale", Anchor: &metadata.Anchor{Path: "other.go"}}, Finding: true, Current: false},
	}
	marks := reviewFileMarkers(files, comments)
	if got := marks["new/readme.md"]; got.Open != 1 || got.Resolved != 1 || got.Outdated != 0 || got.Comments != 3 {
		t.Fatalf("renamed file markers = %+v", got)
	}
	if got := marks["other.go"]; got.Open != 1 || got.Resolved != 0 || got.Outdated != 1 || got.Comments != 1 {
		t.Fatalf("stale file markers = %+v", got)
	}
	tree := buildReviewTreeMarked(files, "new/readme.md", marks)
	node := findTreeNode(tree, "new/readme.md")
	if node == nil || node.ReviewOpen != 1 || node.ReviewResolved != 1 || node.ReviewComments != 3 {
		t.Fatalf("tree markers = %+v", node)
	}
	if old := findTreeNode(tree, "old/readme.md"); old != nil {
		t.Fatalf("old path still has a tree row: %+v", old)
	}
}

func TestRequestFilesReviewProgressMarkersNavigationAndDeepLink(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	base := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/feature", base); err != nil {
		t.Fatal(err)
	}
	head, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["a.txt"] = []byte("alpha\n")
		files["b.txt"] = []byte("beta\n")
		files["c.txt"] = []byte("gamma\n")
		return nil
	}, "add three files", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, head)
	blob := func(path string) string {
		t.Helper()
		sha, err := m.Git().RevParseAny(head + ":" + path)
		if err != nil || sha == "" {
			t.Fatalf("blob %s: %v", path, err)
		}
		return sha
	}
	comment := func(body, path string, line int) *metadata.Comment {
		t.Helper()
		c, err := metadata.NewReviewComment(body, "root", time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		c.Anchor = &metadata.Anchor{Path: path, Side: "new", Line: line, Blob: blob(path)}
		return c
	}
	openA := comment("Please rename alpha.", "a.txt", 1)
	resolvedB := comment("Resolved beta concern.", "b.txt", 1)
	staleB := comment("This comment is stale.", "b.txt", 1)
	staleB.Anchor.Blob = blob("a.txt")
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{openA, resolvedB, staleB},
	}, "root", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID, res.Comments[1].ID, metadata.ThreadResolved, "root", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	openID := res.Comments[0].ID

	filesURL := "/demo/changes/" + req.ID + "/files"
	get := func(who, path string) *httptest.ResponseRecorder {
		t.Helper()
		rw := f.do(t, who, f.web.RequestFiles, "GET", filesURL+"/"+path, nil, map[string]string{"name": "demo", "id": req.ID, "path": path})
		if rw.Code != http.StatusOK {
			t.Fatalf("RequestFiles %s = %d: %s", path, rw.Code, rw.Body)
		}
		return rw
	}

	page := get("alice", "a.txt").Body.String()
	for _, want := range []string{
		`data-review-viewed-key="vole-viewed:demo:` + req.ID + `:alice:` + head + `"`,
		`data-review-position="1" data-review-total="3"`,
		`data-review-progress`,
		`0 of 3 files reviewed · 3 remaining`,
		`data-review-viewed-toggle`,
		`data-review-viewed-reset`,
		`Viewed state is stored in this browser for this revision`,
		`data-review-prev`,
		`title="No previous file"`,
		`data-review-next`,
		`href="` + filesURL + `/b.txt"`,
		`hx-get="` + filesURL + `/b.txt" hx-target="#review-main"`,
		`aria-keyshortcuts="Alt+ArrowRight"`,
		`data-open-findings="1"`,
		`data-resolved-findings="1"`,
		`data-outdated-comments="1"`,
		`data-viewed-mark`,
		`<details class="diff-file" open>`,
		`<details class="diff-hunk" open>`,
		`data-hunk-comments="1"`,
		`id="inline-c-` + openID + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("files page missing %q:\n%s", want, page)
		}
	}
	// The deep-linked inline comment is inside the diff and the hunk summary
	// keeps its count discoverable when the hunk is folded.
	if !strings.Contains(page, `id="inline-c-`+openID+`"`) || !strings.Contains(page, "Please rename alpha.") {
		t.Fatalf("inline review comment is not rendered:\n%s", page)
	}

	// Middle file has both directions; the first and last boundaries disable the
	// missing side rather than linking off the list.
	page = get("alice", "b.txt").Body.String()
	for _, want := range []string{
		`data-review-position="2" data-review-total="3"`,
		`data-review-prev`,
		`href="` + filesURL + `/a.txt"`,
		`data-review-next`,
		`href="` + filesURL + `/c.txt"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("middle file missing %q:\n%s", want, page)
		}
	}
	page = get("alice", "c.txt").Body.String()
	for _, want := range []string{
		`data-review-position="3" data-review-total="3"`,
		`href="` + filesURL + `/b.txt"`,
		`title="No next file"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("last file missing %q:\n%s", want, page)
		}
	}

	// A previous/next click is an HTMX fragment swap of the pane, not a reload:
	// the tree and its markers are not part of the response.
	rw := htmxDo(f, t, "alice", f.web.RequestFiles, "GET", filesURL+"/b.txt", nil,
		map[string]string{"name": "demo", "id": req.ID, "path": "b.txt"})
	fragment := rw.Body.String()
	if rw.Code != http.StatusOK || strings.Contains(fragment, "<!doctype html>") ||
		strings.Contains(fragment, `id="review-tree"`) || !strings.Contains(fragment, `id="review-main"`) ||
		!strings.Contains(fragment, `data-review-position="2" data-review-total="3"`) {
		t.Fatalf("middle file fragment = %d:\n%s", rw.Code, fragment)
	}
	// The browser-local viewed logic and keyboard shortcuts ship in app.js.
	rawApp, err := fs.ReadFile(staticFS, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	app := string(rawApp)
	for _, want := range []string{
		"data-review-viewed-key", "localStorage.getItem(key)", "localStorage.setItem(key",
		"data-review-viewed-toggle", "data-review-viewed-reset",
		"data-review-progress", "is-viewed", "ArrowRight",
		"closest('details')", "htmx:afterSettle",
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js lacks review Files behaviour %q", want)
		}
	}
}

func TestRequestFilesNavigationFollowsTreeOrder(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	base := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/feature", base); err != nil {
		t.Fatal(err)
	}
	head, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Demo\n\nUpdated readme.\n")
		files["docs/a.md"] = []byte("# Docs\n")
		return nil
	}, "update root and add docs", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, head)
	filesURL := "/demo/changes/" + req.ID + "/files"
	get := func(path string) string {
		t.Helper()
		rw := f.do(t, "alice", f.web.RequestFiles, "GET", filesURL+"/"+path, nil,
			map[string]string{"name": "demo", "id": req.ID, "path": path})
		if rw.Code != http.StatusOK {
			t.Fatalf("RequestFiles %q = %d: %s", path, rw.Code, rw.Body)
		}
		return rw.Body.String()
	}

	// A directory sorts above a root file in the tree, so /files opens docs/a.md
	// first and Previous/Next follow the tree rows, not git's inventory order.
	page := get("")
	docs := strings.Index(page, `data-path="docs/a.md"`)
	readme := strings.Index(page, `data-path="README.md"`)
	if docs < 0 || readme < 0 || docs > readme {
		t.Fatalf("tree order is not docs/a.md before README.md (docs=%d readme=%d)", docs, readme)
	}
	for _, want := range []string{
		`data-review-position="1" data-review-total="2"`,
		`title="No previous file"`,
		`href="` + filesURL + `/README.md"`,
		`data-review-next`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("root files page missing %q:\n%s", want, page)
		}
	}
	page = get("README.md")
	for _, want := range []string{
		`data-review-position="2" data-review-total="2"`,
		`href="` + filesURL + `/docs/a.md"`,
		`title="No next file"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("README files page missing %q:\n%s", want, page)
		}
	}
}
