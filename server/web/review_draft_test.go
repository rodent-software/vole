package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/metadata"
)

func TestReviewDraftPersistsStagesAttachmentsAndSubmits(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)
	f.web.LFS = lfs.New(filepath.Join(f.root, "lfs"), 1<<20)

	// Save the summary and decision as a draft, the action of Save draft or the
	// debounced autosave.
	rw := f.do(t, "alice", f.web.SaveReviewDraft, "POST", "/demo/changes/"+req.ID+"/draft", url.Values{
		"csrf": {f.session.CSRF}, "draft": {"1"}, "state": {"changes_requested"},
		"summary": {"Keep **this** summary."}, "base": {"main"}, "head": {head},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("save draft = %d: %s", rw.Code, rw.Body)
	}

	// Stage an inline comment with an uploaded attachment through the normal
	// multipart form path (the no-script path).
	rw = serveMultipart(t, f, "alice", "POST", "/demo/changes/"+req.ID+"/draft/comments", map[string]string{
		"csrf": f.session.CSRF, "path": "README.md", "line": "1", "side": "new",
		"body": "Please cover this line.", "next": "/demo/changes/" + req.ID + "/files/README.md",
	}, []uploadFile{{field: "attachments", name: "preview.png", body: "\x89PNG\r\n\x1a\npreview"}}, f.web.StageRequestReviewComment,
		map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("stage comment = %d: %s", rw.Code, rw.Body)
	}
	if loc := rw.Header().Get("Location"); loc != "/demo/changes/"+req.ID+"/files/README.md" {
		t.Fatalf("stage redirect = %q", loc)
	}

	draft, found, err := metadata.LoadReviewDraft(m.Git(), req.ID, "alice")
	if err != nil || !found || draft == nil {
		t.Fatalf("load draft = %+v, %v, %v", draft, found, err)
	}
	if draft.State != metadata.ReviewStateChangesRequested || draft.Summary != "Keep **this** summary." {
		t.Fatalf("draft summary/state = %+v", draft)
	}
	if len(draft.Comments) != 1 || draft.Comments[0].Body != "Please cover this line." ||
		len(draft.Comments[0].Attachments) != 1 || draft.Comments[0].Attachments[0].Name != "preview.png" {
		t.Fatalf("draft comments = %+v", draft.Comments)
	}
	commentID := draft.Comments[0].ID

	// Conversation, Files, and Commits all render the same Submit review modal
	// and top action with the saved summary, decision, staged count, comment, and
	// attachment preview.
	pages := []struct {
		name string
		call func(rw http.ResponseWriter, r *http.Request)
		path string
	}{
		{"conversation", f.web.RequestView, "/demo/changes/" + req.ID},
		{"files", f.web.RequestFiles, "/demo/changes/" + req.ID + "/files"},
		{"commits", f.web.RequestCommits, "/demo/changes/" + req.ID + "/commits"},
	}
	for _, page := range pages {
		rw = f.do(t, "alice", page.call, "GET", page.path, nil, map[string]string{"name": "demo", "id": req.ID})
		if rw.Code != http.StatusOK {
			t.Fatalf("%s page = %d: %s", page.name, rw.Code, rw.Body)
		}
		body := rw.Body.String()
		for _, want := range []string{
			`id="review-dialog"`, `class="review-dialog"`, `data-review-dialog`,
			`href="#review-dialog"`, `data-review-dialog-open`,
			`aria-controls="review-dialog"`, `noscript.css`,
			`data-review-dialog-close`, `id="review-draft"`, `data-review-draft`,
			`data-review-count>1</span>`,
			"Keep **this** summary.", `value="changes_requested" selected`,
			"Please cover this line.", "preview.png",
			"/demo/changes/" + req.ID + "/draft/comments/" + commentID + "/attachments/preview.png",
			"Edit comment", "Remove", "Save draft", "Submit review",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s page missing %q:\n%s", page.name, want, body)
			}
		}
	}

	// A second browser session for the same account sees the same draft.
	sess2, err := f.sessions.Create("alice", nil, "second-browser")
	if err != nil {
		t.Fatal(err)
	}
	r2 := httptest.NewRequest("GET", "/demo/changes/"+req.ID, nil)
	r2 = r2.WithContext(context.WithValue(r2.Context(), principalKey{}, &principal{account: f.acct, session: sess2}))
	r2.SetPathValue("name", "demo")
	r2.SetPathValue("id", req.ID)
	rw2 := httptest.NewRecorder()
	f.web.RequestView(rw2, r2)
	if rw2.Code != http.StatusOK || !strings.Contains(rw2.Body.String(), "Please cover this line.") {
		t.Fatalf("second session page = %d:\n%s", rw2.Code, rw2.Body)
	}

	// The staged attachment preview is served to the draft owner.
	rw = f.do(t, "alice", f.web.RequestDraftAttachment, "GET",
		"/demo/changes/"+req.ID+"/draft/comments/"+commentID+"/attachments/preview.png", nil,
		map[string]string{"name": "demo", "id": req.ID, "comment": commentID, "path": "preview.png"})
	if rw.Code != http.StatusOK || rw.Body.String() != "\x89PNG\r\n\x1a\npreview" {
		t.Fatalf("draft attachment = %d %q", rw.Code, rw.Body.String())
	}

	// Inline form on Files stages instead of posting immediately, so the button
	// wording is true without JavaScript too.
	rw = f.do(t, "alice", f.web.RequestCommentForm, "GET",
		"/demo/changes/"+req.ID+"/comment-form?path=README.md&line=1&side=new", nil,
		map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), `action="/demo/changes/`+req.ID+`/draft/comments"`) ||
		!strings.Contains(rw.Body.String(), "Add to review") || strings.Contains(rw.Body.String(), `action="/demo/changes/`+req.ID+`/review"`) {
		t.Fatalf("inline form = %d:\n%s", rw.Code, rw.Body)
	}

	// Editing keeps the staged attachment and updates the body.
	rw = serveMultipart(t, f, "alice", "POST", "/demo/changes/"+req.ID+"/draft/comments/"+commentID, map[string]string{
		"csrf": f.session.CSRF, "body": "Please cover this line and the next.",
	}, nil, f.web.EditRequestReviewDraftComment, map[string]string{"name": "demo", "id": req.ID, "comment": commentID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("edit staged comment = %d: %s", rw.Code, rw.Body)
	}
	draft, found, _ = metadata.LoadReviewDraft(m.Git(), req.ID, "alice")
	if !found || len(draft.Comments) != 1 || draft.Comments[0].Body != "Please cover this line and the next." ||
		len(draft.Comments[0].Attachments) != 1 {
		t.Fatalf("draft after edit = %+v", draft)
	}

	// Submitting the draft makes one review with the summary, decision, comment,
	// and attachment, and removes the draft in the same write.
	rw = f.do(t, "alice", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{
		"csrf": {f.session.CSRF}, "draft": {"1"}, "state": {"changes_requested"},
		"summary": {"Keep **this** summary."}, "base": {"main"}, "head": {head},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("submit draft review = %d: %s", rw.Code, rw.Body)
	}
	loaded, err := metadata.GetRequest(m.Git(), req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Reviews) != 1 || loaded.Reviews[0].State != metadata.ReviewStateChangesRequested ||
		strings.TrimSpace(loaded.Reviews[0].Body) != "Keep **this** summary." || len(loaded.Reviews[0].Comments) != 1 {
		t.Fatalf("submitted review = %+v", loaded.Reviews)
	}
	submitted := loaded.Reviews[0].Comments[0]
	if strings.TrimSpace(submitted.Body) != "Please cover this line and the next." || len(submitted.Attachments) != 1 ||
		submitted.Attachments[0].Name != "preview.png" {
		t.Fatalf("submitted comment = %+v", submitted)
	}
	if _, found, err := metadata.LoadReviewDraft(m.Git(), req.ID, "alice"); err != nil || found {
		t.Fatalf("draft survived submission: found=%v err=%v", found, err)
	}
	rw = f.do(t, "alice", f.web.RequestAttachment, "GET",
		"/demo/changes/"+req.ID+"/comments/"+submitted.ID+"/attachments/preview.png", nil,
		map[string]string{"name": "demo", "id": req.ID, "comment": submitted.ID, "path": "preview.png"})
	if rw.Code != http.StatusOK || rw.Body.String() != "\x89PNG\r\n\x1a\npreview" {
		t.Fatalf("submitted attachment = %d %q", rw.Code, rw.Body.String())
	}
}

func TestReviewDraftStaleHeadWarningRetargetAndDiscard(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	oldHead := seedCommit(t, f, m)
	req := seedRequest(t, f, m, oldHead)

	rw := f.do(t, "alice", f.web.SaveReviewDraft, "POST", "/demo/changes/"+req.ID+"/draft", url.Values{
		"csrf": {f.session.CSRF}, "draft": {"1"}, "state": {"commented"},
		"summary": {"Old head summary."}, "base": {"main"}, "head": {oldHead},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("save draft = %d: %s", rw.Code, rw.Body)
	}
	rw = f.do(t, "alice", f.web.StageRequestReviewComment, "POST", "/demo/changes/"+req.ID+"/draft/comments", url.Values{
		"csrf": {f.session.CSRF}, "path": {"README.md"}, "line": {"1"}, "side": {"new"}, "body": {"Old line note."},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("stage comment = %d: %s", rw.Code, rw.Body)
	}

	// Move the followed branch and the request head.
	newHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["main.go"] = []byte("package main\n\nfunc main() { println(\"moved\") }\n")
		return nil
	}, "move head", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestHead(m.Git(), req.ID, newHead, "feature", "alice"); err != nil {
		t.Fatal(err)
	}

	// The stale warning is visible without opening a panel, and adding a comment
	// to the new head is refused until the draft is moved explicitly.
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("request page = %d: %s", rw.Code, rw.Body)
	}
	page := rw.Body.String()
	for _, want := range []string{"This draft targets an older head.", "Move draft to current head", "Discard draft", `data-review-stale="true"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("stale page missing %q:\n%s", want, page)
		}
	}
	rw = f.do(t, "alice", f.web.StageRequestReviewComment, "POST", "/demo/changes/"+req.ID+"/draft/comments", url.Values{
		"csrf": {f.session.CSRF}, "path": {"README.md"}, "line": {"1"}, "side": {"new"}, "body": {"New line note."},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusConflict {
		t.Fatalf("stage on stale draft = %d: %s", rw.Code, rw.Body)
	}

	// Submitting the stale draft is refused and keeps the edited summary.
	rw = f.do(t, "alice", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{
		"csrf": {f.session.CSRF}, "draft": {"1"}, "state": {"commented"},
		"summary": {"Still editing on the old head."}, "base": {"main"}, "head": {oldHead},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusConflict {
		t.Fatalf("stale submit = %d: %s", rw.Code, rw.Body)
	}
	draft, found, err := metadata.LoadReviewDraft(m.Git(), req.ID, "alice")
	if err != nil || !found || draft.Summary != "Still editing on the old head." || draft.Head != oldHead {
		t.Fatalf("draft after stale submit = %+v, found=%v err=%v", draft, found, err)
	}

	// Retargeting explicitly moves the draft to the current head.
	rw = f.do(t, "alice", f.web.RetargetRequestReviewDraft, "POST", "/demo/changes/"+req.ID+"/draft/retarget", url.Values{
		"csrf": {f.session.CSRF},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("retarget = %d: %s", rw.Code, rw.Body)
	}
	draft, found, _ = metadata.LoadReviewDraft(m.Git(), req.ID, "alice")
	if !found || draft.Head != newHead {
		t.Fatalf("retargeted draft = %+v, found=%v", draft, found)
	}
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	if strings.Contains(rw.Body.String(), "This draft targets an older head.") {
		t.Fatalf("retargeted page still shows stale warning:\n%s", rw.Body)
	}

	// Move the head again and discard the draft explicitly.
	newerHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["main.go"] = []byte("package main\n\nfunc main() { println(\"moved again\") }\n")
		return nil
	}, "move head again", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestHead(m.Git(), req.ID, newerHead, "feature", "alice"); err != nil {
		t.Fatal(err)
	}
	rw = f.do(t, "alice", f.web.DiscardRequestReviewDraft, "POST", "/demo/changes/"+req.ID+"/draft/discard", url.Values{
		"csrf": {f.session.CSRF},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("discard = %d: %s", rw.Code, rw.Body)
	}
	if _, found, err := metadata.LoadReviewDraft(m.Git(), req.ID, "alice"); err != nil || found {
		t.Fatalf("draft survived discard: found=%v err=%v", found, err)
	}
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	if strings.Contains(rw.Body.String(), "This draft targets an older head.") {
		t.Fatalf("discarded page still shows stale warning:\n%s", rw.Body)
	}
}

func TestReviewDraftValidationErrorKeepsSummary(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	// The comments field is malformed JSON, so the submission fails after the
	// draft summary has been saved.
	rw := f.do(t, "alice", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{
		"csrf": {f.session.CSRF}, "draft": {"1"}, "state": {"changes_requested"},
		"summary": {"Summary survives a validation failure."}, "comments": {"not json"},
		"base": {"main"}, "head": {head},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("invalid review submit = %d: %s", rw.Code, rw.Body)
	}
	draft, found, err := metadata.LoadReviewDraft(m.Git(), req.ID, "alice")
	if err != nil || !found || draft.Summary != "Summary survives a validation failure." ||
		draft.State != metadata.ReviewStateChangesRequested {
		t.Fatalf("draft after validation failure = %+v, found=%v err=%v", draft, found, err)
	}
	rw = f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "Summary survives a validation failure.") {
		t.Fatalf("page after validation failure = %d:\n%s", rw.Code, rw.Body)
	}
}

func TestReviewDraftLegacySubmissionKeepsStagedComments(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	rw := f.do(t, "alice", f.web.SaveReviewDraft, "POST", "/demo/changes/"+req.ID+"/draft", url.Values{
		"csrf": {f.session.CSRF}, "draft": {"1"}, "state": {"commented"},
		"summary": {"Combined summary."}, "base": {"main"}, "head": {head},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("save draft = %d: %s", rw.Code, rw.Body)
	}
	rw = f.do(t, "alice", f.web.StageRequestReviewComment, "POST", "/demo/changes/"+req.ID+"/draft/comments", url.Values{
		"csrf": {f.session.CSRF}, "path": {"README.md"}, "line": {"1"}, "side": {"new"}, "body": {"Staged draft comment."},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("stage comment = %d: %s", rw.Code, rw.Body)
	}

	// A legacy caller that posts comments JSON alongside an existing draft must
	// not lose the staged draft comments when the drop happens.
	rw = f.do(t, "alice", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{
		"csrf": {f.session.CSRF}, "state": {"commented"}, "summary": {"Combined summary."},
		"base": {"main"}, "head": {head},
		"comments": {`[{"body":"Legacy comment.","path":"README.md","line":1,"side":"new"}]`},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("legacy submit = %d: %s", rw.Code, rw.Body)
	}
	loaded, err := metadata.GetRequest(m.Git(), req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Reviews) != 1 || len(loaded.Reviews[0].Comments) != 2 {
		t.Fatalf("legacy review comments = %+v", loaded.Reviews)
	}
	bodies := map[string]bool{}
	for _, c := range loaded.Reviews[0].Comments {
		bodies[strings.TrimSpace(c.Body)] = true
	}
	if !bodies["Staged draft comment."] || !bodies["Legacy comment."] {
		t.Fatalf("legacy review bodies = %v", bodies)
	}
	if _, found, err := metadata.LoadReviewDraft(m.Git(), req.ID, "alice"); err != nil || found {
		t.Fatalf("draft survived legacy submission: found=%v err=%v", found, err)
	}
}

func TestReviewDraftStaleEditRefused(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	oldHead := seedCommit(t, f, m)
	req := seedRequest(t, f, m, oldHead)

	rw := f.do(t, "alice", f.web.SaveReviewDraft, "POST", "/demo/changes/"+req.ID+"/draft", url.Values{
		"csrf": {f.session.CSRF}, "draft": {"1"}, "state": {"commented"},
		"summary": {"Old head summary."}, "base": {"main"}, "head": {oldHead},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("save draft = %d: %s", rw.Code, rw.Body)
	}
	rw = f.do(t, "alice", f.web.StageRequestReviewComment, "POST", "/demo/changes/"+req.ID+"/draft/comments", url.Values{
		"csrf": {f.session.CSRF}, "path": {"README.md"}, "line": {"1"}, "side": {"new"}, "body": {"Original."},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("stage comment = %d: %s", rw.Code, rw.Body)
	}
	draft, found, err := metadata.LoadReviewDraft(m.Git(), req.ID, "alice")
	if err != nil || !found || len(draft.Comments) != 1 {
		t.Fatalf("draft = %+v, found=%v err=%v", draft, found, err)
	}
	commentID := draft.Comments[0].ID

	newHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["main.go"] = []byte("package main\n\nfunc main() { println(\"moved\") }\n")
		return nil
	}, "move head", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestHead(m.Git(), req.ID, newHead, "feature", "alice"); err != nil {
		t.Fatal(err)
	}

	rw = serveMultipart(t, f, "alice", "POST", "/demo/changes/"+req.ID+"/draft/comments/"+commentID, map[string]string{
		"csrf": f.session.CSRF, "body": "Edited stale comment.",
	}, nil, f.web.EditRequestReviewDraftComment, map[string]string{"name": "demo", "id": req.ID, "comment": commentID})
	if rw.Code != http.StatusConflict {
		t.Fatalf("stale edit = %d: %s", rw.Code, rw.Body)
	}
	draft, found, err = metadata.LoadReviewDraft(m.Git(), req.ID, "alice")
	if err != nil || !found || len(draft.Comments) != 1 || draft.Comments[0].Body != "Original." {
		t.Fatalf("stale edit changed comment: %+v, found=%v err=%v", draft, found, err)
	}
}
