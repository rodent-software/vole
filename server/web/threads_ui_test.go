package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

func TestReviewThreadKindsResolutionAndRevisions(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	// One request for changes and one ordinary anchored comment. A hidden form
	// field and submit button can both post kind; finding wins.
	rw := f.do(t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{
		"body": {"Please fix this."}, "path": {"README.md"}, "line": {"1"}, "side": {"new"},
		"kind": {"comment", "finding"},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("add finding = %d: %s", rw.Code, rw.Body)
	}
	findingLoc := rw.Header().Get("Location")
	if !strings.Contains(findingLoc, "/files/README.md") {
		t.Fatalf("finding location = %q", findingLoc)
	}
	rw = f.do(t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{
		"body": {"Just a note."}, "path": {"README.md"}, "line": {"1"}, "side": {"new"},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("add comment = %d: %s", rw.Code, rw.Body)
	}
	loaded, err := metadata.GetRequest(m.Git(), req.ID)
	if err != nil {
		t.Fatal(err)
	}
	var finding, comment *metadata.Comment
	for i := range loaded.Comments {
		c := &loaded.Comments[i]
		if strings.TrimSpace(c.Body) == "Please fix this." {
			finding = c
		} else {
			comment = c
		}
	}
	if finding == nil || comment == nil {
		t.Fatalf("comments = %+v", loaded.Comments)
	}
	if finding.Kind != metadata.CommentKindFinding || finding.Severity != "" || finding.Head != head {
		t.Fatalf("finding metadata = %+v", finding)
	}
	if comment.Kind != metadata.CommentKindComment || comment.Severity != "" || comment.Head != head {
		t.Fatalf("comment metadata = %+v", comment)
	}

	// The default page shows finding status and the plain comment without
	// counting the comment as review debt.
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", rw.Code, rw.Body)
	}
	body := rw.Body.String()
	for _, want := range []string{
		`class="conversation-feed"`, `class="comment-thread-head"`,
		`class="chips review-filters"`, `hx-target="#request-discussion"`, `hx-swap="outerHTML"`,
		`hx-get="/demo/changes/` + req.ID, `All <span class="chip-count">2</span>`,
		`Open <span class="chip-count">1</span>`, `Resolved <span class="chip-count">0</span>`,
		"Changes requested", "Request changes", "Post comment",
		`title="Changes requested — must be resolved before merging"`,
		`class="comment-action-button"`, "head " + shortCommit(head), "Just a note.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("page missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"Outdated <span", "Earlier revisions", "thread-round", "comment-resolution"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("page still renders removed review grouping %q:\n%s", unwanted, body)
		}
	}
	if strings.Contains(body, "finding total") || strings.Contains(body, "All threads") {
		t.Fatalf("page still renders the old summary metrics:\n%s", body)
	}
	if !strings.Contains(body, "/comments/"+finding.ID+"/resolve") {
		t.Fatalf("finding has no resolve form:\n%s", body)
	}
	if strings.Contains(body, "/comments/"+comment.ID+"/resolve") {
		t.Fatalf("plain comment has a resolve form:\n%s", body)
	}

	// A filtered view excludes the other kind. HTMX gets only the discussion
	// fragment so changing a filter does not reload the rest of the page.
	rw = htmxDo(f, t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID+"?threads=open", nil,
		map[string]string{"name": "demo", "id": req.ID})
	filtered := rw.Body.String()
	if rw.Code != http.StatusOK || !strings.Contains(filtered, "Please fix this.") || strings.Contains(filtered, "Just a note.") ||
		!strings.Contains(filtered, `id="request-discussion"`) || strings.Contains(filtered, "<!doctype html>") ||
		strings.Contains(filtered, `id="request-description"`) {
		t.Fatalf("open filter fragment = %d:\n%s", rw.Code, rw.Body)
	}
	// The plain link still works without HTMX.
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID+"?threads=open", nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "Please fix this.") || strings.Contains(rw.Body.String(), "Just a note.") {
		t.Fatalf("open filter = %d:\n%s", rw.Code, rw.Body)
	}

	// Resolve and reopen through the web handlers; comments refuse both.
	rw = f.do(t, "alice", f.web.ResolveRequestThread, "POST", "/demo/changes/"+req.ID+"/comments/"+finding.ID+"/resolve", nil,
		map[string]string{"name": "demo", "id": req.ID, "comment": finding.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("resolve = %d: %s", rw.Code, rw.Body)
	}
	loaded, _ = metadata.GetRequest(m.Git(), req.ID)
	if ts := loaded.Threads[finding.ID]; ts.State != metadata.ThreadResolved || ts.By != "alice" || ts.Head != head {
		t.Fatalf("resolution = %+v", loaded.Threads)
	}
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	for _, want := range []string{
		`Open <span class="chip-count">0</span>`, `Resolved <span class="chip-count">1</span>`,
		"Resolved by", "/comments/" + finding.ID + "/unresolve",
	} {
		if !strings.Contains(rw.Body.String(), want) {
			t.Fatalf("resolved page missing %q:\n%s", want, rw.Body)
		}
	}
	rw = f.do(t, "alice", f.web.ResolveRequestThread, "POST", "/demo/changes/"+req.ID+"/comments/"+comment.ID+"/resolve", nil,
		map[string]string{"name": "demo", "id": req.ID, "comment": comment.ID})
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("resolve comment = %d: %s", rw.Code, rw.Body)
	}
	rw = f.do(t, "alice", f.web.UnresolveRequestThread, "POST", "/demo/changes/"+req.ID+"/comments/"+finding.ID+"/unresolve", nil,
		map[string]string{"name": "demo", "id": req.ID, "comment": finding.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("unresolve = %d: %s", rw.Code, rw.Body)
	}

	// Move the head: both comments are now from an older revision and their
	// anchors no longer match. They stay in the same conversation list; the Files
	// tab header flags them as outdated instead of hiding them behind a filter.
	newHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Demo changed\n")
		return nil
	}, "second feature commit", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestHead(m.Git(), req.ID, newHead, "feature", "alice"); err != nil {
		t.Fatal(err)
	}
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	body = rw.Body.String()
	for _, want := range []string{"older revision", "Please fix this.", "Just a note."} {
		if !strings.Contains(body, want) {
			t.Fatalf("moved-head page missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"outdated anchor", "the file has changed since this comment", "Earlier revisions", "Outdated <span"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("moved-head page still renders %q:\n%s", unwanted, body)
		}
	}
	// A removed filter name falls back to all rather than hiding old comments.
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID+"?threads=outdated", nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "Please fix this.") || !strings.Contains(rw.Body.String(), "Just a note.") {
		t.Fatalf("legacy outdated filter = %d:\n%s", rw.Code, rw.Body)
	}
	rw = f.do(t, "alice", f.web.RequestFiles, "GET", "/demo/changes/"+req.ID+"/files/README.md", nil,
		map[string]string{"name": "demo", "id": req.ID, "path": "README.md"})
	filesBody := rw.Body.String()
	if rw.Code != http.StatusOK || !strings.Contains(filesBody, "2 outdated comments") ||
		!strings.Contains(filesBody, `class="outdated-comments"`) ||
		strings.Contains(filesBody, "original line changed") ||
		strings.Contains(filesBody, `id="inline-c-`+finding.ID+`"`) {
		t.Fatalf("files tab = %d:\n%s", rw.Code, rw.Body)
	}
}

// The change page reads from the index on a GET with a request memo. A resolved
// finding must still render as resolved there, not only on the git fallback the
// write paths use.
func TestResolvedFindingPageThroughIndex(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	finding, err := metadata.NewRequestComment("Please fix this.", "alice", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	finding.Kind = metadata.CommentKindFinding
	finding.Head = head
	finding.Anchor = &metadata.Anchor{Path: "README.md", Side: "new", Line: 1, Blob: head}
	if err := metadata.AddRequestComment(m.Git(), req.ID, finding, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID, finding.ID,
		metadata.ThreadResolved, "alice", time.Now().UTC().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	r := withMemo(f.requestFor(t, "alice", "GET", "/demo/changes/"+req.ID, nil))
	r.SetPathValue("name", "demo")
	r.SetPathValue("id", req.ID)
	rw := httptest.NewRecorder()
	f.web.RequestView(rw, r)
	if rw.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", rw.Code, rw.Body)
	}
	body := rw.Body.String()
	for _, want := range []string{
		`Open <span class="chip-count">0</span>`, `Resolved <span class="chip-count">1</span>`, "Resolved by",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("resolved indexed page missing %q:\n%s", want, body)
		}
	}
	loaded, err := f.web.Index.Request(m.ID, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.OpenFindings()) != 0 {
		t.Fatalf("indexed open findings = %v, want none", loaded.OpenFindings())
	}
	if ts := loaded.Threads[finding.ID]; ts.State != metadata.ThreadResolved || ts.By != "alice" || ts.Head != head {
		t.Fatalf("indexed thread state = %+v", loaded.Threads)
	}
}

func TestInlineReplyComposerDraftAndFindingControls(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	rw := f.do(t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{
		"body": {"Root comment."}, "path": {"README.md"}, "line": {"1"}, "side": {"new"},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("add comment = %d: %s", rw.Code, rw.Body)
	}
	loaded, err := metadata.GetRequest(m.Git(), req.ID)
	if err != nil || len(loaded.Comments) == 0 {
		t.Fatalf("comments = %+v, %v", loaded, err)
	}
	rootID := loaded.Comments[0].ID

	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", rw.Code, rw.Body)
	}
	page := rw.Body.String()
	if strings.Contains(page, `class="reply-context"`) {
		t.Fatalf("nested reply still renders redundant reply-context:\n%s", page)
	}
	for _, unwanted := range []string{"data-comment-severity", "Non-blocking", "Post finding", "reply-parent", "Replying to"} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("page still renders old review control %q:\n%s", unwanted, page)
		}
	}
	for _, want := range []string{
		`data-comment-kind-input`, `Post comment`, `Request changes`,
		`data-comment-reply data-reply-for="` + rootID + `" hidden`,
		`name="reply_to" value="` + rootID + `" data-reply-input`,
		`Cancel reply`, `Root comment.`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("page missing %q:\n%s", want, page)
		}
	}

	// A refused inline reply reopens that card's composer with the draft and error
	// beside it rather than falling back to the general composer.
	rw = htmxDo(f, t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{
		"csrf": {f.session.CSRF}, "body": {"Draft reply."}, "reply_to": {rootID},
		"path": {"README.md"}, "line": {"1"}, "side": {"new"},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("refused reply = %d: %s", rw.Code, rw.Body)
	}
	body := rw.Body.String()
	for _, want := range []string{
		"a reply belongs to its parent thread",
		`role="alert"`, `data-form-error`, `data-comment-reply data-reply-for="` + rootID + `"`,
		"Draft reply.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("refused reply missing %q:\n%s", want, body)
		}
	}

	// A successful HTMX reply returns the thread with the new comment marked as the
	// one to focus and scroll to.
	rw = htmxDo(f, t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{
		"csrf": {f.session.CSRF}, "body": {"Posted reply."}, "reply_to": {rootID},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("posted reply = %d: %s", rw.Code, rw.Body)
	}
	body = rw.Body.String()
	if !strings.Contains(body, "Posted reply.") || !strings.Contains(body, `data-posted="`) {
		t.Fatalf("posted reply response missing post marker:\n%s", body)
	}
	if !strings.Contains(body, `<details class="thread-replies" data-replies-for="`+rootID+`">`) ||
		strings.Contains(body, `class="thread-replies" open`) ||
		strings.Contains(body, `data-replies-for="`+rootID+`" open`) {
		t.Fatalf("posted reply should render in a collapsed replies toggle:\n%s", body)
	}
}
