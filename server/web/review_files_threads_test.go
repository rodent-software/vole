package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

type filesThreadFixture struct {
	f        *webFixture
	req      *metadata.Request
	rootID   string
	replyID  string
	staleID  string
	baseHead string
	head     string
}

func seedFilesThreadFixture(t *testing.T) filesThreadFixture {
	t.Helper()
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
		files["README.md"] = []byte("# Changed\n\nUpdated line.\nline 4\nline 5\nline 6\nline 7\nline 8\nline 9\n")
		return nil
	}, "update readme", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, head)
	headBlob, err := m.Git().RevParseAny(head + ":README.md")
	if err != nil || headBlob == "" {
		t.Fatalf("head blob: %q, %v", headBlob, err)
	}
	baseBlob, err := m.Git().RevParseAny(base + ":README.md")
	if err != nil || baseBlob == "" {
		t.Fatalf("base blob: %q, %v", baseBlob, err)
	}
	now := time.Now().UTC()
	root, err := metadata.NewReviewComment("Root thread body.", "alice", now)
	if err != nil {
		t.Fatal(err)
	}
	root.Anchor = &metadata.Anchor{Path: "README.md", Side: "new", Line: 3, Blob: headBlob}
	stale, err := metadata.NewReviewComment("Stale thread body.", "alice", now.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	stale.Anchor = &metadata.Anchor{Path: "README.md", Side: "new", Line: 1, Blob: baseBlob}
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{root, stale},
	}, "alice", now)
	if err != nil {
		t.Fatal(err)
	}
	rootID := res.Comments[0].ID
	staleID := res.Comments[1].ID
	reply, err := metadata.NewRequestComment("Reply thread body.", "bob", now.Add(2*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddReviewReply(m.Git(), req.ID, rootID, reply, "bob"); err != nil {
		t.Fatal(err)
	}
	return filesThreadFixture{
		f: f, req: req, rootID: rootID, replyID: reply.ID, staleID: staleID,
		baseHead: base, head: head,
	}
}

func TestRequestFilesRendersThreadRootRepliesOutdatedAndPermissions(t *testing.T) {
	t.Parallel()
	x := seedFilesThreadFixture(t)
	filesURL := "/demo/changes/" + x.req.ID + "/files/README.md"
	rw := x.f.do(t, "alice", x.f.web.RequestFiles, "GET", filesURL, nil,
		map[string]string{"name": "demo", "id": x.req.ID, "path": "README.md"})
	if rw.Code != http.StatusOK {
		t.Fatalf("RequestFiles = %d: %s", rw.Code, rw.Body)
	}
	page := rw.Body.String()
	for _, want := range []string{
		`id="inline-c-` + x.rootID + `"`,
		`id="c-` + x.rootID + `"`,
		`id="c-` + x.replyID + `"`,
		`class="thread-replies" data-replies-for="` + x.rootID + `"`,
		"Root thread body.",
		"Reply thread body.",
		`action="/demo/changes/` + x.req.ID + `/comments/` + x.rootID + `/resolve"`,
		`hx-target="#inline-c-` + x.rootID + `"`,
		`action="/demo/changes/` + x.req.ID + `/comments/` + x.rootID + `/edit"`,
		`action="/demo/changes/` + x.req.ID + `/comments/` + x.rootID + `/delete"`,
		`data-reply-to="` + x.replyID + `"`,
		`name="surface" value="files"`,
		`name="file" value="README.md"`,
		`href="/demo/changes/` + x.req.ID + `#c-` + x.rootID + `"`,
		`1 outdated comment`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("files page missing %q:\n%s", want, page)
		}
	}
	for _, unwanted := range []string{
		`<details class="thread-replies-more"`,
		`class="comment-snippet"`,
		`<span class="muted">on <code>README.md:3</code>`,
		`id="outdated-c-` + x.staleID + `"`,
		`id="inline-c-` + x.staleID + `"`,
		"Stale thread body.",
		"Originally on <code>README.md:1</code>",
	} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("files page unexpectedly rendered outdated or repeated inline context %q:\n%s", unwanted, page)
		}
	}
	// Anonymous readers can see the thread and its snippet, but no write controls.
	rw = x.f.do(t, "", x.f.web.RequestFiles, "GET", filesURL, nil,
		map[string]string{"name": "demo", "id": x.req.ID, "path": "README.md"})
	if rw.Code != http.StatusOK {
		t.Fatalf("anonymous RequestFiles = %d: %s", rw.Code, rw.Body)
	}
	anon := rw.Body.String()
	for _, want := range []string{"Root thread body.", "Reply thread body."} {
		if !strings.Contains(anon, want) {
			t.Fatalf("anonymous files page missing %q:\n%s", want, anon)
		}
	}
	for _, forbidden := range []string{
		`data-reply-to=`, `comment-reply-form`, `/resolve"`, `/unresolve"`,
		`/edit"`, `/delete"`, `data-comment-edit`, "Stale thread body.",
	} {
		if strings.Contains(anon, forbidden) {
			t.Fatalf("anonymous files page exposed %q:\n%s", forbidden, anon)
		}
	}
}

func TestConversationShowsCompactSnippetAndExpandedReplies(t *testing.T) {
	t.Parallel()
	x := seedFilesThreadFixture(t)
	rw := x.f.do(t, "alice", x.f.web.RequestView, "GET", "/demo/changes/"+x.req.ID, nil,
		map[string]string{"name": "demo", "id": x.req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("RequestView = %d: %s", rw.Code, rw.Body)
	}
	page := rw.Body.String()
	for _, want := range []string{
		`<div class="comment-snippet">`,
		`<code>README.md:3</code>`,
		`title="View in Files"`,
		`<div class="snippet-line anchor">`,
		`<details class="snippet-more">`,
		`Show full context (6 lines)`,
		`<div class="thread-replies" data-replies-for="` + x.rootID + `">`,
		`id="c-` + x.replyID + `"`,
		"Reply thread body.",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("conversation page missing %q:\n%s", want, page)
		}
	}
	if strings.Count(page, "README.md:3") != 1 {
		t.Fatalf("conversation page repeated the anchor outside the comment header:\n%s", page)
	}
	for _, unwanted := range []string{
		`<details class="comment-snippet"`,
		`class="snippet-head"`,
		`class="thread-replies-more"`,
	} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("conversation page unexpectedly rendered %q:\n%s", unwanted, page)
		}
	}
}

func TestRequestFilesLongInlineThreadShowsLatestAndFoldsEarlier(t *testing.T) {
	t.Parallel()
	x := seedFilesThreadFixture(t)
	m, err := x.f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	var extraIDs []string
	var bodies []string
	for i := 0; i < 3; i++ {
		body := "Additional reply " + string(rune('A'+i)) + "."
		reply, err := metadata.NewRequestComment(body, "bob", now.Add(time.Duration(i+3)*time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.AddReviewReply(m.Git(), x.req.ID, x.rootID, reply, "bob"); err != nil {
			t.Fatal(err)
		}
		extraIDs = append(extraIDs, reply.ID)
		bodies = append(bodies, body)
	}
	latestID := extraIDs[len(extraIDs)-1]
	latestBody := bodies[len(bodies)-1]
	filesURL := "/demo/changes/" + x.req.ID + "/files/README.md"
	rw := x.f.do(t, "alice", x.f.web.RequestFiles, "GET", filesURL, nil,
		map[string]string{"name": "demo", "id": x.req.ID, "path": "README.md"})
	if rw.Code != http.StatusOK {
		t.Fatalf("RequestFiles = %d: %s", rw.Code, rw.Body)
	}
	page := rw.Body.String()
	for _, want := range []string{
		`<details class="thread-replies-more" data-replies-for="` + x.rootID + `">`,
		`Show 3 earlier replies`,
		latestBody,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("long inline thread missing %q:\n%s", want, page)
		}
	}
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	latest := htmlNodeByID(doc, "c-"+latestID)
	if latest == nil {
		t.Fatalf("latest reply card missing:\n%s", page)
	}
	if htmlHasAncestorClass(latest, "thread-replies-more") {
		t.Fatalf("latest reply was folded with the earlier replies:\n%s", page)
	}
	first := htmlNodeByID(doc, "c-"+x.replyID)
	if first == nil || !htmlHasAncestorClass(first, "thread-replies-more") {
		t.Fatalf("earlier reply was not folded behind the disclosure:\n%s", page)
	}
}

func TestRequestFilesThreadActionsSwapInPlaceAndUpdateConversation(t *testing.T) {
	t.Parallel()
	x := seedFilesThreadFixture(t)
	commentURL := "/demo/changes/" + x.req.ID + "/comments/"
	values := map[string]string{"name": "demo", "id": x.req.ID}
	// Resolve from the Files tab: a thread fragment, not the conversation page.
	rw := htmxDo(x.f, t, "alice", x.f.web.ResolveRequestThread, "POST",
		commentURL+x.rootID+"/resolve", url.Values{"surface": {"files"}, "file": {"README.md"}},
		withComment(values, x.rootID))
	if rw.Code != http.StatusOK {
		t.Fatalf("resolve from files = %d: %s", rw.Code, rw.Body)
	}
	resolved := rw.Body.String()
	for _, want := range []string{
		`id="inline-c-` + x.rootID + `"`,
		`id="c-` + x.rootID + `"`,
		`id="c-` + x.replyID + `"`,
		"Root thread body.",
		"Reply thread body.",
		`hx-post="/demo/changes/` + x.req.ID + `/comments/` + x.rootID + `/unresolve"`,
		`hx-target="#inline-c-` + x.rootID + `"`,
		"chip-resolved",
		`name="surface" value="files"`,
	} {
		if !strings.Contains(resolved, want) {
			t.Fatalf("resolved Files fragment missing %q:\n%s", want, resolved)
		}
	}
	if strings.Contains(resolved, "<!doctype html>") || strings.Contains(resolved, `id="request-discussion"`) {
		t.Fatalf("resolve swapped in the conversation instead of the inline thread:\n%s", resolved)
	}
	m, err := x.f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := metadata.GetRequest(m.Git(), x.req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ts := loaded.Threads[x.rootID]; ts.State != metadata.ThreadResolved {
		t.Fatalf("thread state after resolve = %+v", ts)
	}

	// Conversation reflects the resolution.
	conv := x.f.do(t, "alice", x.f.web.RequestView, "GET", "/demo/changes/"+x.req.ID, nil,
		map[string]string{"name": "demo", "id": x.req.ID})
	if conv.Code != http.StatusOK || !strings.Contains(conv.Body.String(), "Resolved by") ||
		!strings.Contains(conv.Body.String(), "Reply thread body.") {
		t.Fatalf("conversation after Files resolve = %d:\n%s", conv.Code, conv.Body)
	}

	// Reopen from the Files tab.
	rw = htmxDo(x.f, t, "alice", x.f.web.UnresolveRequestThread, "POST",
		commentURL+x.rootID+"/unresolve", url.Values{"surface": {"files"}, "file": {"README.md"}},
		withComment(values, x.rootID))
	if rw.Code != http.StatusOK {
		t.Fatalf("reopen from files = %d: %s", rw.Code, rw.Body)
	}
	reopened := rw.Body.String()
	if !strings.Contains(reopened, `id="inline-c-`+x.rootID+`"`) ||
		!strings.Contains(reopened, `/comments/`+x.rootID+`/resolve"`) ||
		!strings.Contains(reopened, "chip-unresolved") ||
		strings.Contains(reopened, "<!doctype html>") {
		t.Fatalf("reopened Files fragment = %d:\n%s", rw.Code, reopened)
	}

	// Reply from the Files tab.
	rw = htmxDo(x.f, t, "alice", x.f.web.AddRequestComment, "POST",
		commentURL[:len(commentURL)-len("comments/")]+"comments", url.Values{
			"body": {"Files posted reply."}, "reply_to": {x.rootID}, "surface": {"files"}, "file": {"README.md"},
		}, values)
	if rw.Code != http.StatusOK {
		t.Fatalf("reply from files = %d: %s", rw.Code, rw.Body)
	}
	replied := rw.Body.String()
	if strings.Contains(replied, "<!doctype html>") ||
		!strings.Contains(replied, `id="inline-c-`+x.rootID+`"`) ||
		!strings.Contains(replied, "Files posted reply.") ||
		!strings.Contains(replied, `data-posted="`) {
		t.Fatalf("reply Files fragment = %d:\n%s", rw.Code, replied)
	}
	loaded, err = metadata.GetRequest(m.Git(), x.req.ID)
	if err != nil {
		t.Fatal(err)
	}
	newReplyID := ""
	for _, c := range loaded.AllReviewComments() {
		if strings.Contains(c.Body, "Files posted reply.") {
			newReplyID = c.ID
		}
	}
	if newReplyID == "" || !strings.Contains(replied, `id="c-`+newReplyID+`"`) {
		t.Fatalf("new reply not rendered in Files fragment (id=%q):\n%s", newReplyID, replied)
	}
	conv = x.f.do(t, "alice", x.f.web.RequestView, "GET", "/demo/changes/"+x.req.ID, nil,
		map[string]string{"name": "demo", "id": x.req.ID})
	if !strings.Contains(conv.Body.String(), "Files posted reply.") {
		t.Fatalf("conversation is missing the Files reply:\n%s", conv.Body)
	}

	// Edit from the Files tab swaps the same inline thread.
	rw = htmxDo(x.f, t, "alice", x.f.web.EditRequestComment, "POST",
		commentURL+x.rootID+"/edit", url.Values{"body": {"Root edited from Files."}, "surface": {"files"}, "file": {"README.md"}},
		withComment(values, x.rootID))
	if rw.Code != http.StatusOK {
		t.Fatalf("edit from files = %d: %s", rw.Code, rw.Body)
	}
	edited := rw.Body.String()
	if strings.Contains(edited, "<!doctype html>") || !strings.Contains(edited, "Root edited from Files.") ||
		strings.Contains(edited, "Root thread body.") {
		t.Fatalf("edit Files fragment = %d:\n%s", rw.Code, edited)
	}

	// Delete a reply from the Files tab; the root stays and the reply becomes a tombstone.
	rw = htmxDo(x.f, t, "alice", x.f.web.DeleteRequestComment, "POST",
		commentURL+x.replyID+"/delete", url.Values{"surface": {"files"}, "file": {"README.md"}},
		withComment(values, x.replyID))
	if rw.Code != http.StatusOK {
		t.Fatalf("delete reply from files = %d: %s", rw.Code, rw.Body)
	}
	deleted := rw.Body.String()
	if strings.Contains(deleted, "<!doctype html>") || !strings.Contains(deleted, `id="inline-c-`+x.rootID+`"`) ||
		!strings.Contains(deleted, "Root edited from Files.") || !strings.Contains(deleted, "Comment deleted") {
		t.Fatalf("delete Files fragment = %d:\n%s", rw.Code, deleted)
	}
}

func TestRequestFilesPlainOutdatedThreadWritesRedirectToOutdatedAnchor(t *testing.T) {
	t.Parallel()
	x := seedFilesThreadFixture(t)
	commentURL := "/demo/changes/" + x.req.ID + "/comments/"
	values := map[string]string{"name": "demo", "id": x.req.ID}
	want := "/demo/changes/" + x.req.ID + "/files/README.md#outdated-c-" + x.staleID

	// Plain form posts from an outdated thread (resolve/edit/delete) share the
	// same redirect target; it must name the outdated wrapper, not inline-c-.
	rw := x.f.do(t, "alice", x.f.web.ResolveRequestThread, "POST",
		commentURL+x.staleID+"/resolve",
		url.Values{"surface": {"files"}, "file": {"README.md"}},
		withComment(values, x.staleID))
	if rw.Code != http.StatusSeeOther || rw.Header().Get("Location") != want {
		t.Fatalf("plain outdated resolve = %d %q, want 303 %q", rw.Code, rw.Header().Get("Location"), want)
	}
	rw = x.f.do(t, "alice", x.f.web.EditRequestComment, "POST",
		commentURL+x.staleID+"/edit",
		url.Values{"body": {"Stale edited."}, "surface": {"files"}, "file": {"README.md"}},
		withComment(values, x.staleID))
	if rw.Code != http.StatusSeeOther || rw.Header().Get("Location") != want {
		t.Fatalf("plain outdated edit = %d %q, want 303 %q", rw.Code, rw.Header().Get("Location"), want)
	}
}

func TestRequestFilesRootDeleteRemovesThreadLikeReload(t *testing.T) {
	t.Parallel()
	x := seedFilesThreadFixture(t)
	commentURL := "/demo/changes/" + x.req.ID + "/comments/"
	values := map[string]string{"name": "demo", "id": x.req.ID}
	rw := htmxDo(x.f, t, "alice", x.f.web.DeleteRequestComment, "POST",
		commentURL+x.rootID+"/delete",
		url.Values{"surface": {"files"}, "file": {"README.md"}},
		withComment(values, x.rootID))
	if rw.Code != http.StatusOK {
		t.Fatalf("delete root from files = %d: %s", rw.Code, rw.Body)
	}
	if body := rw.Body.String(); body != "" {
		t.Fatalf("delete root Files fragment = %q, want empty removal", body)
	}

	filesURL := "/demo/changes/" + x.req.ID + "/files/README.md"
	page := x.f.do(t, "alice", x.f.web.RequestFiles, "GET", filesURL, nil,
		map[string]string{"name": "demo", "id": x.req.ID, "path": "README.md"})
	if page.Code != http.StatusOK {
		t.Fatalf("RequestFiles after root delete = %d: %s", page.Code, page.Body)
	}
	body := page.Body.String()
	for _, gone := range []string{
		"Root thread body.",
		"Reply thread body.",
		`id="inline-c-` + x.rootID + `"`,
		`id="outdated-c-` + x.rootID + `"`,
	} {
		if strings.Contains(body, gone) {
			t.Fatalf("Files page after root delete still contains %q:\n%s", gone, body)
		}
	}
}

func withComment(values map[string]string, commentID string) map[string]string {
	out := make(map[string]string, len(values)+1)
	for k, v := range values {
		out[k] = v
	}
	out["comment"] = commentID
	return out
}
