package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
	"rodent.software/vole/metadata"
)

func TestSubmittedReviewRendersAndResolvesThreads(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	rw := f.do(t, "alice", f.web.StageRequestReviewComment, "POST", "/demo/changes/"+req.ID+"/draft/comments", url.Values{
		"state": {"changes_requested"}, "path": {"README.md"}, "line": {"1"}, "side": {"new"},
		"body": {"Please fix this."},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("stage review comment = %d: %s", rw.Code, rw.Body)
	}
	rw = f.do(t, "alice", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{
		"draft": {"1"}, "state": {"changes_requested"}, "summary": {"Review summary"},
		"base": {"main"}, "head": {head},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("submit review = %d: %s", rw.Code, rw.Body)
	}
	if loc := rw.Header().Get("Location"); !strings.Contains(loc, "#review-") {
		t.Fatalf("review location = %q", loc)
	}
	rw = f.do(t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{
		"body": {"Just a note."},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("add discussion comment = %d: %s", rw.Code, rw.Body)
	}
	loaded, err := metadata.GetRequest(m.Git(), req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Reviews) != 1 || len(loaded.Reviews[0].Comments) != 1 || len(loaded.Comments) != 1 {
		t.Fatalf("loaded request = %+v", loaded)
	}
	review := loaded.Reviews[0]
	findingID := review.Comments[0].ID
	if review.State != metadata.ReviewStateChangesRequested || strings.TrimSpace(review.Body) != "Review summary" {
		t.Fatalf("review = %+v", review)
	}
	discussionID := loaded.Comments[0].ID

	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", rw.Code, rw.Body)
	}
	body := rw.Body.String()
	for _, want := range []string{
		`review-card`, `id="review-` + review.ID + `"`, "Review summary",
		"Please fix this.", "Just a note.", "Changes requested",
		`data-review-form`, `name="state"`, "Submit review",
		"Open <span class=\"chip-count\">1</span>", "Resolved <span class=\"chip-count\">0</span>",
		"/comments/" + findingID + "/resolve",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("page missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "/comments/"+discussionID+"/resolve") {
		t.Fatalf("discussion comment has a resolve form:\n%s", body)
	}
	if !strings.Contains(body, ">Open</span>") || strings.Contains(body, ">Unresolved</span>") {
		t.Fatalf("review thread chip does not describe the thread state:\n%s", body)
	}
	if strings.Contains(body, `data-comment-kind-input`) || strings.Contains(body, "value=\"finding\"") {
		t.Fatalf("page still renders finding-kind controls:\n%s", body)
	}

	// Filter to open review threads only.
	rw = htmxDo(f, t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID+"?threads=open", nil,
		map[string]string{"name": "demo", "id": req.ID})
	filtered := rw.Body.String()
	if rw.Code != http.StatusOK || !strings.Contains(filtered, "Please fix this.") ||
		!strings.Contains(filtered, `id="request-discussion"`) || strings.Contains(filtered, "<!doctype html>") {
		t.Fatalf("open filter fragment = %d:\n%s", rw.Code, rw.Body)
	}

	// Resolve the review thread; discussion comments refuse resolution.
	rw = f.do(t, "alice", f.web.ResolveRequestThread, "POST", "/demo/changes/"+req.ID+"/comments/"+findingID+"/resolve", nil,
		map[string]string{"name": "demo", "id": req.ID, "comment": findingID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("resolve = %d: %s", rw.Code, rw.Body)
	}
	loaded, _ = metadata.GetRequest(m.Git(), req.ID)
	if ts := loaded.Threads[findingID]; ts.State != metadata.ThreadResolved || ts.By != "alice" || ts.Head != head {
		t.Fatalf("resolution = %+v", loaded.Threads)
	}
	rw = f.do(t, "alice", f.web.ResolveRequestThread, "POST", "/demo/changes/"+req.ID+"/comments/"+discussionID+"/resolve", nil,
		map[string]string{"name": "demo", "id": req.ID, "comment": discussionID})
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("resolve discussion = %d: %s", rw.Code, rw.Body)
	}
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	for _, want := range []string{
		"Open <span class=\"chip-count\">0</span>", "Resolved <span class=\"chip-count\">1</span>",
		"Resolved by", "/comments/" + findingID + "/unresolve",
	} {
		if !strings.Contains(rw.Body.String(), want) {
			t.Fatalf("resolved page missing %q:\n%s", want, rw.Body)
		}
	}
	rw = f.do(t, "alice", f.web.UnresolveRequestThread, "POST", "/demo/changes/"+req.ID+"/comments/"+findingID+"/unresolve", nil,
		map[string]string{"name": "demo", "id": req.ID, "comment": findingID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("unresolve = %d: %s", rw.Code, rw.Body)
	}
}

func TestReviewCardsAreFlatAndCollapsible(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)
	now := time.Now().UTC()

	openFinding := reviewCommentForTest(t, "Please tighten this.", "alice", now)
	resolvedFinding := reviewCommentForTest(t, "Already addressed.", "alice", now.Add(time.Second))
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head, Body: "Review summary."},
		Comments: []*metadata.Comment{openFinding, resolvedFinding},
	}, "alice", now)
	if err != nil {
		t.Fatal(err)
	}
	resolvedID := reviewCommentID(t, res.Comments, "Already addressed.")
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID, resolvedID,
		metadata.ThreadResolved, "alice", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	openID := reviewCommentID(t, res.Comments, "Please tighten this.")
	reply := reviewCommentForTest(t, "Done in the next push.", "dev", now.Add(3*time.Second))
	if err := metadata.AddReviewReply(m.Git(), req.ID, openID, reply, "dev"); err != nil {
		t.Fatal(err)
	}

	rw := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", rw.Code, rw.Body)
	}
	body := rw.Body.String()
	for _, want := range []string{
		`<section class="comment review-card" id="review-` + res.Review.ID + `">`,
		`<header class="comment-head review-card-summary">`,
		`class="chip review-target chip-current"`,
		`class="review-counts"`,
		`title="1 open review thread"`,
		`title="1 resolved review thread"`,
		`<section class="comment review-finding unresolved" id="c-` + openID + `">`,
		`<section class="comment review-finding resolved" id="c-` + resolvedID + `">`,
		`<header class="review-finding-summary">`,
		`<div class="thread-replies" data-replies-for="` + openID + `">`,
		`<span class="finding-excerpt muted">Already addressed.</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("request page missing expanded review markup %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `article class="comment finding`) {
		t.Fatalf("review findings still render as nested cards:\n%s", body)
	}
	if strings.Contains(body, "finding-state") {
		t.Fatalf("finding header still renders the duplicate state icon:\n%s", body)
	}
	if strings.Contains(body, `class="review-meta"`) || strings.Contains(body, `class="review-meta-item"`) {
		t.Fatalf("review card still renders a separate meta row:\n%s", body)
	}
	if strings.Contains(body, `<span class="review-summary-excerpt muted">Review summary.</span>`) {
		t.Fatalf("expanded review card repeats its summary in a collapsed excerpt:\n%s", body)
	}
	// Current-head findings are sections, not disclosures, resolved or not.
	if strings.Contains(body, `<details class="comment review-finding unresolved"`) ||
		strings.Contains(body, `<details class="comment review-finding resolved"`) {
		t.Fatalf("current-head findings should not be collapsible:\n%s", body)
	}

	// Each comment is its own card: findings are not inside the review card,
	// and replies are not inside their finding card.
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	reviewCard := htmlNodeByID(doc, "review-"+res.Review.ID)
	if reviewCard == nil {
		t.Fatalf("review card missing:\n%s", body)
	}
	if htmlHasClass(reviewCard, "review-finding") || htmlDescendantHasClass(reviewCard, "review-finding") {
		t.Fatalf("findings are nested inside the review card:\n%s", body)
	}
	findingCard := htmlNodeByID(doc, "c-"+openID)
	if findingCard == nil || !htmlHasClass(findingCard, "review-finding") {
		t.Fatalf("finding card missing:\n%s", body)
	}
	if htmlHasAncestorClass(findingCard, "review-card") {
		t.Fatalf("finding card is nested inside the review card:\n%s", body)
	}
	findingHeader := htmlChildByClass(findingCard, "review-finding-summary")
	findingBody := htmlChildByClass(findingCard, "review-finding-body")
	if findingHeader == nil || findingBody == nil {
		t.Fatalf("finding card lacks a header or body:\n%s", body)
	}
	for _, class := range []string{"comment-tools", "comment-reply-button", "thread-state-form"} {
		if !htmlDescendantHasClass(findingHeader, class) {
			t.Fatalf("finding header lacks %q actions:\n%s", class, body)
		}
		if htmlDescendantHasClass(findingBody, class) {
			t.Fatalf("finding body still carries %q actions:\n%s", class, body)
		}
	}
	replyCard := htmlNodeByID(doc, "c-"+reply.ID)
	if replyCard == nil || !htmlHasClass(replyCard, "comment") {
		t.Fatalf("reply card missing:\n%s", body)
	}
	if htmlHasAncestorClass(replyCard, "review-card") || htmlHasAncestorClass(replyCard, "review-finding") {
		t.Fatalf("reply card is nested inside another card:\n%s", body)
	}
}

func htmlNodeByID(n *html.Node, id string) *html.Node {
	if n.Type == html.ElementNode {
		for _, attr := range n.Attr {
			if attr.Key == "id" && attr.Val == id {
				return n
			}
		}
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if found := htmlNodeByID(child, id); found != nil {
			return found
		}
	}
	return nil
}

func htmlChildByClass(n *html.Node, class string) *html.Node {
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && htmlHasClass(child, class) {
			return child
		}
	}
	return nil
}

func htmlHasClass(n *html.Node, class string) bool {
	for _, attr := range n.Attr {
		if attr.Key != "class" {
			continue
		}
		for _, got := range strings.Fields(attr.Val) {
			if got == class {
				return true
			}
		}
	}
	return false
}

func htmlDescendantHasTag(n *html.Node, tag string) bool {
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && child.Data == tag {
			return true
		}
		if htmlDescendantHasTag(child, tag) {
			return true
		}
	}
	return false
}

func htmlDescendantHasClass(n *html.Node, class string) bool {
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && htmlHasClass(child, class) {
			return true
		}
		if htmlDescendantHasClass(child, class) {
			return true
		}
	}
	return false
}

func htmlHasAncestorClass(n *html.Node, class string) bool {
	for parent := n.Parent; parent != nil; parent = parent.Parent {
		if parent.Type == html.ElementNode && htmlHasClass(parent, class) {
			return true
		}
	}
	return false
}

func TestDeletedReviewFindingKeepsReplies(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)
	now := time.Now().UTC()

	finding := reviewCommentForTest(t, "Please tighten this.", "alice", now)
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{finding},
	}, "alice", now)
	if err != nil {
		t.Fatal(err)
	}
	findingID := reviewCommentID(t, res.Comments, "Please tighten this.")
	reply := reviewCommentForTest(t, "Still following up.", "dev", now.Add(time.Second))
	if err := metadata.AddReviewReply(m.Git(), req.ID, findingID, reply, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.DeleteRequestComment(m.Git(), req.ID, findingID, "alice"); err != nil {
		t.Fatal(err)
	}

	rw := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", rw.Code, rw.Body)
	}
	body := rw.Body.String()
	for _, want := range []string{
		`id="c-` + findingID + `"`, `Comment deleted`,
		`<div class="thread-replies" data-replies-for="` + findingID + `">`,
		`id="c-` + reply.ID + `"`, "Still following up.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("deleted finding page missing %q:\n%s", want, body)
		}
	}
}

func TestReviewOnlyConversationHasNoEmptyState(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	finding, err := metadata.NewReviewComment("Please fix this.", "alice", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateCommented, Head: head},
		Comments: []*metadata.Comment{finding},
	}, "alice", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	rw := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", rw.Code, rw.Body)
	}
	body := rw.Body.String()
	if !strings.Contains(body, `class="review-threads"`) || !strings.Contains(body, "Please fix this.") {
		t.Fatalf("request page missing nested review thread:\n%s", body)
	}
	if strings.Contains(body, "No comments yet.") {
		t.Fatalf("review-only conversation rendered an empty comments state:\n%s", body)
	}
}

func TestResolvedReviewThreadPage(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	finding, err := metadata.NewReviewComment("Please fix this.", "alice", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	finding.Anchor = &metadata.Anchor{Path: "README.md", Side: "new", Line: 1, Blob: head}
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{finding},
	}, "alice", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	findingID := res.Comments[0].ID
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID, findingID,
		metadata.ThreadResolved, "alice", time.Now().UTC().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	rw := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", rw.Code, rw.Body)
	}
	body := rw.Body.String()
	for _, want := range []string{
		`Open <span class="chip-count">0</span>`, `Resolved <span class="chip-count">1</span>`, "Resolved by",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("resolved page missing %q:\n%s", want, body)
		}
	}
	loaded, err := metadata.GetRequest(m.Git(), req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.OpenReviewThreads()) != 0 {
		t.Fatalf("open findings = %v, want none", loaded.OpenReviewThreads())
	}
	if ts := loaded.Threads[findingID]; ts.State != metadata.ThreadResolved || ts.By != "alice" || ts.Head != head {
		t.Fatalf("thread state = %+v", loaded.Threads)
	}
}

func TestCommentedReviewNoteIsNotAReviewThread(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	note, err := metadata.NewReviewComment("Small optional suggestion.", "alice", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateCommented, Head: head},
		Comments: []*metadata.Comment{note},
	}, "alice", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	noteID := res.Comments[0].ID

	page := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if page.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", page.Code, page.Body)
	}
	body := page.Body.String()
	if !strings.Contains(body, "Small optional suggestion.") {
		t.Fatalf("commented review note is not rendered:\n%s", body)
	}
	if strings.Contains(body, "/comments/"+noteID+"/resolve") {
		t.Fatalf("commented review note rendered a resolve action:\n%s", body)
	}
	if strings.Contains(body, ">Unresolved</span>") || strings.Contains(body, "1 open review thread") {
		t.Fatalf("commented review note counted as an open finding:\n%s", body)
	}
}

func TestInlineReviewComposerAndReplyDraft(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	rw := f.do(t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{
		"body": {"Root comment."},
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
	for _, want := range []string{
		`data-review-form`, `name="state"`, `Submit review`,
		`data-comment-reply data-reply-for="` + rootID + `" hidden`,
		`name="reply_to" value="` + rootID + `" data-reply-input`,
		`Cancel reply`, `Root comment.`, `Post comment`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("page missing %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, `data-comment-kind-input`) || strings.Contains(page, `value="finding"`) {
		t.Fatalf("page still renders finding-kind controls:\n%s", page)
	}

	// Inline review composer appears on Files with staging markup.
	rw = f.do(t, "alice", f.web.RequestCommentForm, "GET", "/demo/changes/"+req.ID+"/comment-form?path=README.md&line=1&side=new", nil,
		map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("inline form = %d: %s", rw.Code, rw.Body)
	}
	inline := rw.Body.String()
	for _, want := range []string{`data-review-inline`, `Add to review`, `data-inline-comment-cancel`, `name="path"`, `name="body"`} {
		if !strings.Contains(inline, want) {
			t.Fatalf("inline form missing %q:\n%s", want, inline)
		}
	}
	for _, unwanted := range []string{
		`class="inline-comment-card"`, `class="inline-comment-head"`,
		"Review comment on", "This stages the comment", "README.md:1",
	} {
		if strings.Contains(inline, unwanted) {
			t.Fatalf("inline form still renders %q:\n%s", unwanted, inline)
		}
	}

	// A refused reply reopens that card's composer with the draft and error.
	rw = htmxDo(f, t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{
		"csrf": {f.session.CSRF}, "body": {"Draft reply."}, "reply_to": {"01M5JR2JK29KKMAA1T9MDNTRZZ"},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("refused reply = %d: %s", rw.Code, rw.Body)
	}
	body := rw.Body.String()
	for _, want := range []string{
		"is not a comment", `role="alert"`, `data-form-error`, "Draft reply.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("refused reply missing %q:\n%s", want, body)
		}
	}

	// A successful HTMX reply returns the thread with the new comment marked.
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
}
