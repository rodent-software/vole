package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/metadata"
)

func reviewCommentForTest(t *testing.T, body, author string, at time.Time) *metadata.Comment {
	t.Helper()
	c, err := metadata.NewReviewComment(body, author, at)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func reviewCommentID(t *testing.T, comments []*metadata.Comment, body string) string {
	t.Helper()
	for _, c := range comments {
		if c.Body == body {
			return c.ID
		}
	}
	t.Fatalf("review comment %q not found in %+v", body, comments)
	return ""
}

func TestReviewHistoryFiltersAndCountsMatchVisibleThreads(t *testing.T) {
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
		files["README.md"] = []byte("# Updated\n")
		return nil
	}, "update readme", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, head)
	now := time.Now().UTC()

	openFinding := reviewCommentForTest(t, "Open finding on current head.", "root", now)
	resolvedFinding := reviewCommentForTest(t, "Resolved finding on current head.", "root", now.Add(time.Second))
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{openFinding, resolvedFinding},
	}, "root", now)
	if err != nil {
		t.Fatal(err)
	}
	resolvedID := reviewCommentID(t, res.Comments, "Resolved finding on current head.")
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID, resolvedID,
		metadata.ThreadResolved, "root", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}

	resolvedOnly := reviewCommentForTest(t, "Resolved only finding.", "alice", now.Add(3*time.Second))
	res2, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{resolvedOnly},
	}, "alice", now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	resolvedOnlyID := reviewCommentID(t, res2.Comments, "Resolved only finding.")
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID, resolvedOnlyID,
		metadata.ThreadResolved, "alice", now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}

	if rw := f.do(t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments",
		map[string][]string{"body": {"Discussion stays visible."}},
		map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("add discussion comment = %d: %s", rw.Code, rw.Body)
	}

	page := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if page.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", page.Code, page.Body)
	}
	body := page.Body.String()
	for _, want := range []string{
		"Review threads",
		`All <span class="chip-count">3</span>`,
		`Open <span class="chip-count">1</span>`,
		`Resolved <span class="chip-count">2</span>`,
		"Open finding on current head.", "Resolved finding on current head.",
		"Resolved only finding.", "Discussion stays visible.",
		`title="1 open review thread"`, `title="1 resolved review thread"`,
		`id="review-` + res.Review.ID + `"`,
		`id="review-` + res2.Review.ID + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("unfiltered page missing %q:\n%s", want, body)
		}
	}

	openPage := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID+"?threads=open", nil,
		map[string]string{"name": "demo", "id": req.ID})
	if openPage.Code != http.StatusOK {
		t.Fatalf("open filter = %d: %s", openPage.Code, openPage.Body)
	}
	openBody := openPage.Body.String()
	for _, want := range []string{
		`All <span class="chip-count">3</span>`,
		`Open <span class="chip-count">1</span>`,
		`Resolved <span class="chip-count">2</span>`,
		"Open finding on current head.", "Discussion stays visible.",
		`title="1 open review thread"`,
		`id="review-` + res.Review.ID + `"`,
	} {
		if !strings.Contains(openBody, want) {
			t.Fatalf("open filter missing %q:\n%s", want, openBody)
		}
	}
	for _, unwanted := range []string{
		"Resolved finding on current head.", "Resolved only finding.", `id="review-` + res2.Review.ID + `"`,
	} {
		if strings.Contains(openBody, unwanted) {
			t.Fatalf("open filter still shows %q:\n%s", unwanted, openBody)
		}
	}

	resolvedPage := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID+"?threads=resolved", nil,
		map[string]string{"name": "demo", "id": req.ID})
	if resolvedPage.Code != http.StatusOK {
		t.Fatalf("resolved filter = %d: %s", resolvedPage.Code, resolvedPage.Body)
	}
	resolvedBody := resolvedPage.Body.String()
	for _, want := range []string{
		"Resolved finding on current head.", "Resolved only finding.", "Discussion stays visible.",
		`title="1 resolved review thread"`, `id="review-` + res.Review.ID + `"`, `id="review-` + res2.Review.ID + `"`,
	} {
		if !strings.Contains(resolvedBody, want) {
			t.Fatalf("resolved filter missing %q:\n%s", want, resolvedBody)
		}
	}
	if strings.Contains(resolvedBody, "Open finding on current head.") {
		t.Fatalf("resolved filter still shows the open finding:\n%s", resolvedBody)
	}

	openID := reviewCommentID(t, res.Comments, "Open finding on current head.")
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID, openID,
		metadata.ThreadResolved, "root", now.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	emptyPage := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID+"?threads=open", nil,
		map[string]string{"name": "demo", "id": req.ID})
	if emptyPage.Code != http.StatusOK || !strings.Contains(emptyPage.Body.String(), "No review threads match this filter.") ||
		!strings.Contains(emptyPage.Body.String(), "Discussion stays visible.") {
		t.Fatalf("empty open filter = %d:\n%s", emptyPage.Code, emptyPage.Body)
	}
}

func TestReviewHistoryOrdersUnresolvedCurrentFindingsFirst(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	oldHead := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/feature", oldHead); err != nil {
		t.Fatal(err)
	}
	newHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Updated\n")
		return nil
	}, "update readme", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, newHead)
	now := time.Now().UTC()

	oldResolved := reviewCommentForTest(t, "Old head resolved finding.", "alice", now)
	oldRes, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: oldHead},
		Comments: []*metadata.Comment{oldResolved},
	}, "alice", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID,
		reviewCommentID(t, oldRes.Comments, "Old head resolved finding."),
		metadata.ThreadResolved, "alice", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	resolvedCurrent := reviewCommentForTest(t, "Resolved current finding.", "root", now.Add(2*time.Second))
	openCurrent := reviewCommentForTest(t, "Open current finding.", "root", now.Add(3*time.Second))
	curRes, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: newHead},
		Comments: []*metadata.Comment{resolvedCurrent, openCurrent},
	}, "root", now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	curResolvedID := reviewCommentID(t, curRes.Comments, "Resolved current finding.")
	curOpenID := reviewCommentID(t, curRes.Comments, "Open current finding.")
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID, curResolvedID,
		metadata.ThreadResolved, "root", now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	for i, replyBody := range []string{"First chronological reply.", "Second chronological reply."} {
		reply := reviewCommentForTest(t, replyBody, "alice", now.Add(time.Duration(5+i)*time.Second))
		if err := metadata.AddReviewReply(m.Git(), req.ID, curOpenID, reply, "alice"); err != nil {
			t.Fatal(err)
		}
	}

	page := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if page.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", page.Code, page.Body)
	}
	body := page.Body.String()
	positions := []struct {
		name string
		text string
	}{
		{"resolved current", "Resolved current finding."},
		{"open current", "Open current finding."},
		{"current review card", `id="review-` + curRes.Review.ID + `"`},
		{"old review card", `id="review-` + oldRes.Review.ID + `"`},
		{"first reply", "First chronological reply."},
		{"second reply", "Second chronological reply."},
	}
	at := map[string]int{}
	for _, p := range positions {
		idx := strings.Index(body, p.text)
		if idx < 0 {
			t.Fatalf("page missing %s (%q):\n%s", p.name, p.text, body)
		}
		at[p.name] = idx
	}
	if at["current review card"] >= at["old review card"] {
		t.Fatalf("current-head unresolved review card did not sort before older history: %+v", at)
	}
	if at["open current"] >= at["resolved current"] {
		t.Fatalf("unresolved finding did not sort before resolved finding in its card: %+v", at)
	}
	if at["first reply"] >= at["second reply"] {
		t.Fatalf("replies lost chronological order: %+v", at)
	}
}

func TestReviewHistoryMarksStaleAndCurrentDecisions(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	oldHead := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/feature", oldHead); err != nil {
		t.Fatal(err)
	}
	newHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Updated\n")
		return nil
	}, "update readme", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, newHead)
	now := time.Now().UTC()

	oldReview, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review: &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: oldHead, Body: "Old head decision."},
	}, "root", now)
	if err != nil {
		t.Fatal(err)
	}
	firstCurrent, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review: &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: newHead, Body: "First current decision."},
	}, "root", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	latestCurrent, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review: &metadata.Review{State: metadata.ReviewStateDismissed, Head: newHead, Body: "Latest current decision."},
	}, "root", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}

	page := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if page.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", page.Code, page.Body)
	}
	body := page.Body.String()
	for _, want := range []string{
		`<details class="comment review-card older-head" id="review-` + oldReview.Review.ID + `">`,
		`<details class="comment review-card" id="review-` + firstCurrent.Review.ID + `">`,
		`<section class="comment review-card" id="review-` + latestCurrent.Review.ID + `">`,
		`<span class="review-summary-excerpt muted">Old head decision.</span>`,
		"Older head", "Current", "Superseded",
		"does not apply to the current head",
		"Superseded by a later review from root on the current head",
		"Decision applies to the current head",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("page missing %q:\n%s", want, body)
		}
	}
}

func TestReviewDebtSummaryAndBlockedReasonRenderInBrowserAndLiveFragment(t *testing.T) {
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
		files["README.md"] = []byte("# Updated\n")
		return nil
	}, "update readme", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateACL("test", func(a *access.ACL) error {
		a.Protected = []string{"refs/heads/main"}
		no := false
		a.ChecksRequired = &no
		return a.SetEntry("alice", access.Maintain.String())
	}); err != nil {
		t.Fatal(err)
	}
	req, err := metadata.NewRequest("Review debt", "why", "root", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(m.Git(), req, "root"); err != nil {
		t.Fatal(err)
	}
	finding := reviewCommentForTest(t, "Please resolve this finding.", "alice", time.Now().UTC())
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{finding},
	}, "alice", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	// Supersede the changes_requested decision so only the open thread blocks.
	if _, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review: &metadata.Review{State: metadata.ReviewStateApproved, Head: head, Body: "Approved after review."},
	}, "alice", time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}

	page := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if page.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", page.Code, page.Body)
	}
	body := page.Body.String()
	for _, want := range []string{
		`id="request-review-status"`,
		">1 open review thread</a>",
		"/demo/changes/" + req.ID + "?threads=open#request-discussion",
		"1 on the current head",
		"Unresolved review threads must be resolved before merging.",
		`id="request-merge-note" class="muted small">`,
		"has 1 unresolved review thread",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("browser page missing %q:\n%s", want, body)
		}
	}

	live := f.do(t, "alice", f.web.RequestLive, "GET", "/demo/changes/"+req.ID+"/live", nil,
		map[string]string{"name": "demo", "id": req.ID})
	if live.Code != http.StatusOK {
		t.Fatalf("live fragment = %d: %s", live.Code, live.Body)
	}
	fragment := live.Body.String()
	for _, want := range []string{
		`id="request-review-status" hx-swap-oob="outerHTML"`,
		">1 open review thread</a>",
		"/demo/changes/" + req.ID + "?threads=open#request-discussion",
		"Unresolved review threads must be resolved before merging.",
		`id="request-merge-note" class="muted small" hx-swap-oob="outerHTML">`,
		"has 1 unresolved review thread",
	} {
		if !strings.Contains(fragment, want) {
			t.Fatalf("live fragment missing %q:\n%s", want, fragment)
		}
	}

	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID,
		reviewCommentID(t, res.Comments, "Please resolve this finding."),
		metadata.ThreadResolved, "alice", time.Now().UTC().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	live = f.do(t, "alice", f.web.RequestLive, "GET", "/demo/changes/"+req.ID+"/live", nil,
		map[string]string{"name": "demo", "id": req.ID})
	if live.Code != http.StatusOK || !strings.Contains(live.Body.String(), "1 resolved review thread · no open review threads.") ||
		strings.Contains(live.Body.String(), "open review thread</a>") {
		t.Fatalf("resolved live fragment = %d:\n%s", live.Code, live.Body)
	}
}

func TestReviewBaseRetargetLabelsRanksAndCountsAsOlderRevision(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	base := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/next", base); err != nil {
		t.Fatal(err)
	}
	if err := m.Git().UpdateRef("refs/heads/feature", base); err != nil {
		t.Fatal(err)
	}
	head, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Updated\n")
		return nil
	}, "update readme", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, head)
	now := time.Now().UTC()

	staleFinding := reviewCommentForTest(t, "Finding on the old base.", "root", now)
	stale, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Base: "main", Head: head},
		Comments: []*metadata.Comment{staleFinding},
	}, "root", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestBase(m.Git(), req.ID, "next", "root"); err != nil {
		t.Fatal(err)
	}
	currentFinding := reviewCommentForTest(t, "Finding on the current base.", "root", now.Add(time.Minute))
	current, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{currentFinding},
	}, "root", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}

	page := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if page.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", page.Code, page.Body)
	}
	body := page.Body.String()
	for _, want := range []string{
		`<details class="comment review-card older-base" id="review-` + stale.Review.ID + `">`,
		`<section class="comment review-card" id="review-` + current.Review.ID + `">`,
		`<section class="comment review-finding unresolved older-revision" id="c-` + staleFinding.ID + `" data-finding-fold data-open="false">`,
		`<button type="button" class="finding-toggle" data-finding-toggle aria-expanded="false" aria-controls="c-` + staleFinding.ID + `-body" aria-label="Show finding details">`,
		`<span class="finding-excerpt muted">Finding on the old base.</span>`,
		"Older base", "Current", "against base main",
		"does not apply to the current base",
		"Decision applies to the current head",
		">2 open review threads</a>",
		"1 on the current head",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("page missing %q:\n%s", want, body)
		}
	}
	if strings.Index(body, "Finding on the current base.") >= strings.Index(body, "Finding on the old base.") {
		t.Fatalf("current-base finding did not sort before the stale-base finding:\n%s", body)
	}
	if strings.Index(body, `id="review-`+current.Review.ID+`"`) >= strings.Index(body, `id="review-`+stale.Review.ID+`"`) {
		t.Fatalf("current-base review card did not sort before the stale-base card:\n%s", body)
	}

	// The older finding collapses with a header button, so its actions stay
	// outside any disclosure summary.
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	staleCard := htmlNodeByID(doc, "c-"+staleFinding.ID)
	if staleCard == nil {
		t.Fatalf("stale finding card missing:\n%s", body)
	}
	if htmlDescendantHasTag(staleCard, "summary") {
		t.Fatalf("collapsible finding wraps its header in a summary:\n%s", body)
	}
	staleHeader := htmlChildByClass(staleCard, "review-finding-summary")
	if staleHeader == nil || !htmlDescendantHasClass(staleHeader, "comment-tools") {
		t.Fatalf("collapsible finding header lacks its actions:\n%s", body)
	}
	staleBody := htmlChildByClass(staleCard, "review-finding-body")
	if staleBody == nil || htmlDescendantHasClass(staleBody, "comment-tools") {
		t.Fatalf("collapsible finding body carries header actions:\n%s", body)
	}
}
