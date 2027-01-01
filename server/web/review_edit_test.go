package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/metadata"
)

func TestReviewSummaryCanBeEditedFromWebUI(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)
	now := time.Now().UTC()
	finding := reviewCommentForTest(t, "Keep this finding.", "alice", now)
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Body: "Original **summary**"},
		Comments: []*metadata.Comment{finding},
	}, "alice", now)
	if err != nil {
		t.Fatal(err)
	}
	reviewID := res.Review.ID
	editURL := "/demo/changes/" + req.ID + "/reviews/" + reviewID + "/edit"
	values := map[string]string{"name": "demo", "id": req.ID, "review": reviewID}

	page := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if page.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", page.Code, page.Body)
	}
	body := page.Body.String()
	for _, want := range []string{
		`id="review-` + reviewID + `"`,
		`action="` + editURL + `"`,
		`hx-target="#request-discussion"`,
		`name="summary"`,
		"Original **summary**",
		`data-comment-edit`,
		`data-comment-menu`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("request page missing %q:\n%s", want, body)
		}
	}

	// A different non-admin account is refused before anything is written.
	denied := f.do(t, "bob", f.web.EditRequestReview, "POST", editURL,
		url.Values{"summary": {"Not mine."}}, values)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("other account edit = %d: %s", denied.Code, denied.Body)
	}

	// The author's plain form post redirects back to the review card.
	edited := f.do(t, "alice", f.web.EditRequestReview, "POST", editURL,
		url.Values{"summary": {"Edited **summary**"}}, values)
	if edited.Code != http.StatusSeeOther {
		t.Fatalf("edit review = %d: %s", edited.Code, edited.Body)
	}
	if loc := edited.Header().Get("Location"); loc != "/demo/changes/"+req.ID+"#review-"+reviewID {
		t.Fatalf("edit redirect = %q", loc)
	}
	loaded, err := metadata.GetRequest(m.Git(), req.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := loaded.Review(reviewID)
	if got == nil || strings.TrimSpace(got.Body) != "Edited **summary**" || got.State != metadata.ReviewStateChangesRequested ||
		got.Author != "alice" || got.Head != head || got.Base != "main" {
		t.Fatalf("stored review = %+v", got)
	}
	if len(got.Comments) != 1 || strings.TrimSpace(got.Comments[0].Body) != "Keep this finding." {
		t.Fatalf("edit changed review comments: %+v", got.Comments)
	}

	// HTMX swaps the whole conversation with the rendered new summary.
	rw := htmxDo(f, t, "alice", f.web.EditRequestReview, "POST", editURL,
		url.Values{"summary": {"HTMX **updated**"}}, values)
	if rw.Code != http.StatusOK {
		t.Fatalf("htmx edit = %d: %s", rw.Code, rw.Body)
	}
	fragment := rw.Body.String()
	if strings.Contains(fragment, "<!doctype html>") || !strings.Contains(fragment, `id="request-discussion"`) ||
		!strings.Contains(fragment, "HTMX <strong>updated</strong>") ||
		strings.Contains(fragment, "Edited <strong>summary</strong>") {
		t.Fatalf("htmx edit fragment = %d:\n%s", rw.Code, fragment)
	}

	// An admin may repair another account's summary.
	adminEdit := f.do(t, "root", f.web.EditRequestReview, "POST", editURL,
		url.Values{"summary": {"Admin **cleanup**"}}, values)
	if adminEdit.Code != http.StatusSeeOther {
		t.Fatalf("admin edit = %d: %s", adminEdit.Code, adminEdit.Body)
	}
	loaded, _ = metadata.GetRequest(m.Git(), req.ID)
	if got := loaded.Review(reviewID); got == nil || strings.TrimSpace(got.Body) != "Admin **cleanup**" {
		t.Fatalf("admin-edited review = %+v", got)
	}

	// A missing review is a 404; a refused HTMX edit keeps the form and draft open.
	missing := f.do(t, "alice", f.web.EditRequestReview, "POST",
		"/demo/changes/"+req.ID+"/reviews/01ARZ3NDEKTSV4RRFFQ69G5FAV/edit",
		url.Values{"summary": {"Nope"}}, map[string]string{"name": "demo", "id": req.ID, "review": "01ARZ3NDEKTSV4RRFFQ69G5FAV"})
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing review edit = %d", missing.Code)
	}
	tooLong := f.do(t, "alice", f.web.EditRequestReview, "POST", editURL,
		url.Values{"summary": {strings.Repeat("x", metadata.MaxBodyBytes+1)}}, values)
	if tooLong.Code != http.StatusBadRequest {
		t.Fatalf("too-long edit = %d: %s", tooLong.Code, tooLong.Body)
	}
	if loaded, _ := metadata.GetRequest(m.Git(), req.ID); loaded == nil ||
		strings.TrimSpace(loaded.Review(reviewID).Body) != "Admin **cleanup**" {
		t.Fatalf("too-long edit changed the review: %+v", loaded)
	}
}
