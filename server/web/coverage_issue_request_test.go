package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"rodent.software/vole/metadata"
)

func htmxDo(f *webFixture, t *testing.T, who string, handler http.HandlerFunc, method, target string, form url.Values, values map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := f.requestFor(t, who, method, target, form)
	r.Header.Set("HX-Request", "true")
	for k, v := range values {
		r.SetPathValue(k, v)
	}
	rw := httptest.NewRecorder()
	handler(rw, r)
	return rw
}

func TestIssuePagesAndDetailsWrites(t *testing.T) {
	t.Parallel()
	f := newWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	id := loadIssueID(t, m)

	for _, target := range []string{
		"/demo/issues",
		"/demo/issues?state=all&label=bug&assignee=alice&q=public",
		"/demo/issues?state=bogus",
	} {
		rw := f.do(t, "", f.web.Issues, "GET", target, nil, map[string]string{"name": "demo"})
		if rw.Code != http.StatusOK {
			t.Fatalf("Issues %s = %d: %s", target, rw.Code, rw.Body)
		}
	}
	if rw := htmxDo(f, t, "", f.web.Issues, "GET", "/demo/issues", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Issues htmx = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.IssueView, "GET", "/demo/issues/"+id, nil, map[string]string{"name": "demo", "id": id}); rw.Code != http.StatusOK {
		t.Fatalf("IssueView = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.IssueView, "GET", "/demo/issues/bad", nil, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("IssueView bad id = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.NewIssuePage, "GET", "/demo/issues/new", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("NewIssuePage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.NewIssuePage, "GET", "/demo/issues/new", nil, map[string]string{"name": "demo"}); rw.Code == http.StatusOK {
		t.Fatal("anonymous NewIssuePage rendered")
	}
	if rw := f.do(t, "alice", f.web.IssueEditPage, "GET", "/demo/issues/"+id+"/edit", nil, map[string]string{"name": "demo", "id": id}); rw.Code != http.StatusOK {
		t.Fatalf("IssueEditPage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "bob", f.web.IssueEditPage, "GET", "/demo/issues/"+id+"/edit", nil, map[string]string{"name": "demo", "id": id}); rw.Code != http.StatusForbidden {
		t.Fatalf("IssueEditPage bob = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.IssueEditPage, "GET", "/demo/issues/bad/edit", nil, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("IssueEditPage bad id = %d", rw.Code)
	}

	// Full-form edit updates both title and description.
	rw := f.do(t, "alice", f.web.UpdateIssueDetails, "POST", "/demo/issues/"+id, url.Values{
		"title": {"Retitled"}, "body": {"New body"},
	}, map[string]string{"name": "demo", "id": id})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("full issue edit = %d: %s", rw.Code, rw.Body)
	}
	iss, found, err := metadata.LoadIssueAt(m.Git(), metadata.Ref, id)
	if err != nil || !found || iss.Title != "Retitled" || strings.TrimSpace(iss.Description) != "New body" {
		t.Fatalf("edited issue = %+v, found=%v, err=%v", iss, found, err)
	}
	// In-place title edit via HTMX.
	rw = htmxDo(f, t, "alice", f.web.UpdateIssueDetails, "POST", "/demo/issues/"+id, url.Values{
		"field": {"title"}, "title": {"HTMX title"},
	}, map[string]string{"name": "demo", "id": id})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "HTMX title") {
		t.Fatalf("htmx title edit = %d: %s", rw.Code, rw.Body)
	}
	// In-place body edit via HTMX.
	rw = htmxDo(f, t, "alice", f.web.UpdateIssueDetails, "POST", "/demo/issues/"+id, url.Values{
		"field": {"body"}, "body": {"HTMX body"},
	}, map[string]string{"name": "demo", "id": id})
	if rw.Code != http.StatusOK {
		t.Fatalf("htmx body edit = %d: %s", rw.Code, rw.Body)
	}
	// Plain field edits and all refusal paths.
	for name, tc := range map[string]struct {
		who    string
		form   url.Values
		status int
	}{
		"plain title":   {"alice", url.Values{"field": {"title"}, "title": {"Plain title"}}, http.StatusSeeOther},
		"plain body":    {"alice", url.Values{"field": {"body"}, "body": {"Plain body"}}, http.StatusSeeOther},
		"empty title":   {"alice", url.Values{"field": {"title"}, "title": {"  "}}, http.StatusBadRequest},
		"unknown part":  {"alice", url.Values{"field": {"other"}}, http.StatusBadRequest},
		"full empty":    {"alice", url.Values{"title": {" "}, "body": {"x"}}, http.StatusBadRequest},
		"not permitted": {"bob", url.Values{"field": {"title"}, "title": {"Nope"}}, http.StatusForbidden},
	} {
		rw := f.do(t, tc.who, f.web.UpdateIssueDetails, "POST", "/demo/issues/"+id, tc.form, map[string]string{"name": "demo", "id": id})
		if rw.Code != tc.status {
			t.Errorf("%s = %d, want %d: %s", name, rw.Code, tc.status, rw.Body)
		}
	}
	if rw := f.do(t, "alice", f.web.UpdateIssueDetails, "POST", "/demo/issues/bad", url.Values{"title": {"x"}}, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("UpdateIssueDetails bad id = %d", rw.Code)
	}
}

func TestRequestPagesDetailsCommentsAndApproval(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	if rw := f.do(t, "", f.web.Requests, "GET", "/demo/changes", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Requests = %d: %s", rw.Code, rw.Body)
	}
	for _, target := range []string{"/demo/changes?state=all&q=readme", "/demo/changes?state=bogus"} {
		if rw := f.do(t, "", f.web.Requests, "GET", target, nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
			t.Fatalf("Requests %s = %d", target, rw.Code)
		}
	}
	if rw := htmxDo(f, t, "", f.web.Requests, "GET", "/demo/changes", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Requests htmx = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.NewChangePage, "GET", "/demo/changes/new", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("NewChangePage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.NewChangePage, "GET", "/demo/changes/new", nil, map[string]string{"name": "demo"}); rw.Code == http.StatusOK {
		t.Fatal("anonymous NewChangePage rendered")
	}
	if rw := f.do(t, "", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("RequestView = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.RequestView, "GET", "/demo/changes/bad", nil, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("RequestView bad id = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.RequestFiles, "GET", "/demo/changes/"+req.ID+"/files", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("RequestFiles = %d: %s", rw.Code, rw.Body)
	}
	if rw := htmxDo(f, t, "", f.web.RequestFiles, "GET", "/demo/changes/"+req.ID+"/files", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("RequestFiles htmx = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.RequestEditPage, "GET", "/demo/changes/"+req.ID+"/edit", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("RequestEditPage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "bob", f.web.RequestEditPage, "GET", "/demo/changes/"+req.ID+"/edit", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusForbidden {
		t.Fatalf("RequestEditPage bob = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.RequestEditPage, "GET", "/demo/changes/bad/edit", nil, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("RequestEditPage bad = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.RequestCommits, "GET", "/demo/changes/"+req.ID+"/commits", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("RequestCommits = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.RequestRuns, "GET", "/demo/changes/"+req.ID+"/runs", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("RequestRuns = %d: %s", rw.Code, rw.Body)
	}

	// Details edits.
	rw := f.do(t, "alice", f.web.UpdateRequestDetails, "POST", "/demo/changes/"+req.ID, url.Values{
		"title": {"New change title"}, "body": {"New change body"},
	}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("full request edit = %d: %s", rw.Code, rw.Body)
	}
	for name, tc := range map[string]struct {
		who    string
		form   url.Values
		htmx   bool
		status int
	}{
		"htmx title":   {"alice", url.Values{"field": {"title"}, "title": {"HTMX request"}}, true, http.StatusOK},
		"htmx body":    {"alice", url.Values{"field": {"body"}, "body": {"HTMX request body"}}, true, http.StatusOK},
		"plain title":  {"alice", url.Values{"field": {"title"}, "title": {"Plain request"}}, false, http.StatusSeeOther},
		"plain body":   {"alice", url.Values{"field": {"body"}, "body": {"Plain request body"}}, false, http.StatusSeeOther},
		"empty title":  {"alice", url.Values{"field": {"title"}, "title": {" "}}, false, http.StatusBadRequest},
		"unknown part": {"alice", url.Values{"field": {"other"}}, false, http.StatusBadRequest},
		"full empty":   {"alice", url.Values{"title": {" "}}, false, http.StatusBadRequest},
		"forbidden":    {"bob", url.Values{"field": {"title"}, "title": {"No"}}, false, http.StatusForbidden},
	} {
		var rw *httptest.ResponseRecorder
		if tc.htmx {
			rw = htmxDo(f, t, tc.who, f.web.UpdateRequestDetails, "POST", "/demo/changes/"+req.ID, tc.form, map[string]string{"name": "demo", "id": req.ID})
		} else {
			rw = f.do(t, tc.who, f.web.UpdateRequestDetails, "POST", "/demo/changes/"+req.ID, tc.form, map[string]string{"name": "demo", "id": req.ID})
		}
		if rw.Code != tc.status {
			t.Errorf("%s = %d, want %d: %s", name, rw.Code, tc.status, rw.Body)
		}
	}
	if rw := f.do(t, "alice", f.web.UpdateRequestDetails, "POST", "/demo/changes/bad", url.Values{"title": {"x"}}, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("UpdateRequestDetails bad id = %d", rw.Code)
	}

	// Request comments: add, edit, delete and error paths.
	if rw := f.do(t, "", f.web.RequestCommentForm, "GET", "/demo/changes/"+req.ID+"/comment?path=main.go&line=2", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code == http.StatusOK {
		t.Fatal("anonymous RequestCommentForm rendered")
	}
	if rw := f.do(t, "alice", f.web.RequestCommentForm, "GET", "/demo/changes/"+req.ID+"/comment?path=main.go&line=2", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("RequestCommentForm = %d: %s", rw.Code, rw.Body)
	}
	rw = f.do(t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{"body": {"first comment"}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("AddRequestComment = %d: %s", rw.Code, rw.Body)
	}
	reqs, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil || len(reqs) == 0 || len(reqs[0].Comments) != 1 {
		t.Fatalf("loaded request comments = %+v, %v", reqs, err)
	}
	commentID := reqs[0].Comments[0].ID
	if rw := htmxDo(f, t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{"body": {"second"}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("AddRequestComment htmx = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.AddRequestComment, "POST", "/demo/changes/"+req.ID+"/comments", url.Values{"body": {" "}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusBadRequest {
		t.Fatalf("empty request comment = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.EditRequestComment, "POST", "/demo/changes/"+req.ID+"/comments/"+commentID, url.Values{"body": {"edited"}}, map[string]string{"name": "demo", "id": req.ID, "comment": commentID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("EditRequestComment = %d: %s", rw.Code, rw.Body)
	}
	if rw := htmxDo(f, t, "alice", f.web.EditRequestComment, "POST", "/demo/changes/"+req.ID+"/comments/"+commentID, url.Values{"body": {"edited htmx"}}, map[string]string{"name": "demo", "id": req.ID, "comment": commentID}); rw.Code != http.StatusOK {
		t.Fatalf("EditRequestComment htmx = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.EditRequestComment, "POST", "/demo/changes/"+req.ID+"/comments/missing", url.Values{"body": {"edited"}}, map[string]string{"name": "demo", "id": req.ID, "comment": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("EditRequestComment missing = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.DeleteRequestComment, "POST", "/demo/changes/"+req.ID+"/comments/"+commentID, url.Values{}, map[string]string{"name": "demo", "id": req.ID, "comment": commentID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("DeleteRequestComment = %d: %s", rw.Code, rw.Body)
	}

	// Approval through a review by another account; own approval and stale forms are refused.
	if rw := f.do(t, "alice", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{"state": {"approved"}, "summary": {"Looks good"}, "base": {"main"}, "head": {head}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusForbidden {
		t.Fatalf("self approval = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{"state": {"approved"}, "summary": {"Looks good"}, "base": {"main"}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusBadRequest {
		t.Fatalf("approval without head = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{"state": {"approved"}, "summary": {"Looks good"}, "base": {"main"}, "head": {"stale"}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusBadRequest {
		t.Fatalf("stale approval = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{"state": {"approved"}, "summary": {"Looks good"}, "base": {"main"}, "head": {head}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("approval = %d: %s", rw.Code, rw.Body)
	}
	// Body update with attachments absent exercises the HTTP path.
	if rw := f.do(t, "alice", f.web.UpdateRequestDetails, "POST", "/demo/changes/"+req.ID, url.Values{"field": {"body"}, "body": {"updated body"}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("request body update = %d", rw.Code)
	}
}

func TestCreateIssueAndChangeRequestHandlers(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	// Creating an issue via the form; empty/title/assignee guards are covered.
	rw := f.do(t, "alice", f.web.CreateIssue, "POST", "/demo/issues", url.Values{"title": {"Created via web"}, "body": {"b"}, "assignee": {"alice"}}, map[string]string{"name": "demo"})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("CreateIssue = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.CreateIssue, "POST", "/demo/issues", url.Values{"title": {"Bad assignee"}, "assignee": {"nobody"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("CreateIssue bad assignee = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.CreateChangeRequest, "POST", "/demo/changes", url.Values{"title": {"Web change"}, "body": {"b"}, "base": {"main"}, "head": {"feature"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("CreateChangeRequest missing head = %d", rw.Code)
	}
	if err := m.Git().UpdateRef("refs/heads/feature", head); err != nil {
		t.Fatal(err)
	}
	rw = f.do(t, "alice", f.web.CreateChangeRequest, "POST", "/demo/changes", url.Values{"title": {"Web change"}, "body": {"b"}, "base": {"main"}, "head": {"feature"}}, map[string]string{"name": "demo"})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("CreateChangeRequest = %d: %s", rw.Code, rw.Body)
	}
	for _, tc := range []struct {
		name string
		form url.Values
	}{
		{"no title", url.Values{"base": {"main"}, "head": {"feature"}}},
		{"no head branch", url.Values{"title": {"x"}, "base": {"main"}, "head": {"missing"}}},
		{"metadata branch", url.Values{"title": {"x"}, "base": {"main"}, "head": {"vole"}}},
	} {
		if rw := f.do(t, "alice", f.web.CreateChangeRequest, "POST", "/demo/changes", tc.form, map[string]string{"name": "demo"}); rw.Code == http.StatusSeeOther {
			t.Errorf("%s unexpectedly succeeded", tc.name)
		}
	}
}
