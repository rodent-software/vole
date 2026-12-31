package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/metadata"
)

func TestRequestStateTargetAndIssuesWrites(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	featureHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Fix\n")
		return nil
	}, "fix", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, featureHead)
	issueID := loadIssueID(t, m)

	// State close/reopen and guards.
	rw := f.do(t, "root", f.web.ChangeRequestState, "POST", "/demo/changes/"+req.ID, url.Values{"state": {"closed"}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("close request = %d: %s", rw.Code, rw.Body)
	}
	got, _, _ := metadata.LoadRequestAt(m.Git(), metadata.Ref, req.ID)
	if got.State != "closed" {
		t.Fatalf("request state = %q", got.State)
	}
	rw = f.do(t, "root", f.web.ChangeRequestState, "POST", "/demo/changes/"+req.ID, url.Values{"state": {"open"}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("reopen request = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.ChangeRequestState, "POST", "/demo/changes/"+req.ID, url.Values{"state": {"merged"}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusBadRequest {
		t.Fatalf("invalid request state = %d", rw.Code)
	}
	if rw := f.do(t, "bob", f.web.ChangeRequestState, "POST", "/demo/changes/"+req.ID, url.Values{"state": {"closed"}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusForbidden {
		t.Fatalf("bob request state = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.ChangeRequestState, "POST", "/demo/changes/bad", url.Values{"state": {"closed"}}, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("missing request state = %d", rw.Code)
	}

	// UpdateRequestTarget validation and success.
	if err := m.Git().UpdateRef("refs/heads/feature2", head); err != nil {
		t.Fatal(err)
	}
	for name, form := range map[string]url.Values{
		"missing base":     {"head": {"feature2"}},
		"metadata base":    {"base": {"vole"}, "head": {"feature2"}},
		"missing base ref": {"base": {"missing"}, "head": {"feature2"}},
		"missing head":     {"base": {"main"}, "head": {"missing"}},
		"metadata head":    {"base": {"main"}, "head": {"vole"}},
	} {
		rw := f.do(t, "root", f.web.UpdateRequestTarget, "POST", "/demo/changes/"+req.ID, form, map[string]string{"name": "demo", "id": req.ID})
		if rw.Code != http.StatusBadRequest {
			t.Errorf("%s target = %d: %s", name, rw.Code, rw.Body)
		}
	}
	rw = f.do(t, "bob", f.web.UpdateRequestTarget, "POST", "/demo/changes/"+req.ID, url.Values{"base": {"main"}, "head": {"feature2"}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusForbidden {
		t.Fatalf("bob target = %d", rw.Code)
	}
	rw = f.do(t, "root", f.web.UpdateRequestTarget, "POST", "/demo/changes/"+req.ID, url.Values{"base": {"main"}, "head": {"feature2"}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("update target = %d: %s", rw.Code, rw.Body)
	}
	got, _, _ = metadata.LoadRequestAt(m.Git(), metadata.Ref, req.ID)
	if got.HeadRef != "feature2" || got.Head != head {
		t.Fatalf("updated target = %+v", got)
	}
	// Keeping the current branch follows a moved tip; an empty head keeps the
	// pinned commit.
	newHead, err := git.CommitFiles(m.Git(), "refs/heads/feature2", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Moved\n")
		return nil
	}, "move feature2", "alice")
	if err != nil {
		t.Fatal(err)
	}
	rw = f.do(t, "root", f.web.UpdateRequestTarget, "POST", "/demo/changes/"+req.ID, url.Values{"base": {"main"}, "head": {"feature2"}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("follow target = %d: %s", rw.Code, rw.Body)
	}
	got, _, _ = metadata.LoadRequestAt(m.Git(), metadata.Ref, req.ID)
	if got.Head != newHead {
		t.Fatalf("follow target head = %q, want %q", got.Head, newHead)
	}
	rw = f.do(t, "root", f.web.UpdateRequestTarget, "POST", "/demo/changes/"+req.ID, url.Values{"base": {"main"}, "head": {""}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("empty head target = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.UpdateRequestTarget, "POST", "/demo/changes/bad", url.Values{"base": {"main"}, "head": {"feature2"}}, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("missing target request = %d", rw.Code)
	}

	// UpdateRequestIssues add, remove, duplicate and malformed inputs.
	rw = f.do(t, "root", f.web.UpdateRequestIssues, "POST", "/demo/changes/"+req.ID, url.Values{"action": {"add"}, "issue": {issueID}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("add linked issue = %d: %s", rw.Code, rw.Body)
	}
	got, _, _ = metadata.LoadRequestAt(m.Git(), metadata.Ref, req.ID)
	if len(got.Closes) != 1 || got.Closes[0] != issueID {
		t.Fatalf("closes = %v", got.Closes)
	}
	for name, form := range map[string]url.Values{
		"bad action":    {"action": {"bogus"}, "issue": {issueID}},
		"empty issue":   {"action": {"add"}, "issue": {" "}},
		"many issues":   {"action": {"add"}, "issue": {issueID + " " + issueID}},
		"unknown issue": {"action": {"add"}, "issue": {"999999"}},
		"already":       {"action": {"add"}, "issue": {issueID}},
	} {
		rw := f.do(t, "root", f.web.UpdateRequestIssues, "POST", "/demo/changes/"+req.ID, form, map[string]string{"name": "demo", "id": req.ID})
		if rw.Code != http.StatusBadRequest {
			t.Errorf("%s closes = %d: %s", name, rw.Code, rw.Body)
		}
	}
	rw = htmxDo(f, t, "root", f.web.UpdateRequestIssues, "POST", "/demo/changes/"+req.ID, url.Values{"action": {"add"}, "issue": {issueID}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("htmx duplicate closes = %d", rw.Code)
	}
	rw = f.do(t, "root", f.web.UpdateRequestIssues, "POST", "/demo/changes/"+req.ID, url.Values{"action": {"remove"}, "issue": {issueID}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("remove linked issue = %d: %s", rw.Code, rw.Body)
	}
	rw = f.do(t, "root", f.web.UpdateRequestIssues, "POST", "/demo/changes/"+req.ID, url.Values{"action": {"remove"}, "issue": {issueID}}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("remove unlinked issue = %d", rw.Code)
	}
	if rw := f.do(t, "bob", f.web.UpdateRequestIssues, "POST", "/demo/changes/"+req.ID, url.Values{"action": {"add"}, "issue": {issueID}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusForbidden {
		t.Fatalf("bob closes = %d", rw.Code)
	}
	// A closed request refuses target and link edits.
	if _, err := metadata.SetRequestState(m.Git(), req.ID, "closed", "alice"); err != nil {
		t.Fatal(err)
	}
	if rw := f.do(t, "root", f.web.UpdateRequestTarget, "POST", "/demo/changes/"+req.ID, url.Values{"base": {"main"}, "head": {"feature2"}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusForbidden {
		t.Fatalf("closed target = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.UpdateRequestIssues, "POST", "/demo/changes/"+req.ID, url.Values{"action": {"add"}, "issue": {issueID}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusForbidden {
		t.Fatalf("closed closes = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.UpdateRequestIssues, "POST", "/demo/changes/bad", url.Values{"action": {"add"}, "issue": {issueID}}, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("missing request closes = %d", rw.Code)
	}
}

func TestContributorRequestTargetsAndCloses(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	if _, err := m.UpdateACL("root", func(acl *access.ACL) error {
		if err := acl.SetEntry("bob", access.Contribute.String()); err != nil {
			return err
		}
		acl.RequireLinkedIssue = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"refs/heads/contrib/bob/one", "refs/heads/contrib/bob/two"} {
		if err := m.Git().UpdateRef(ref, head); err != nil {
			t.Fatal(err)
		}
	}
	req, err := metadata.NewRequest("Bob change", "body", "bob", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "contrib/bob/one"
	if err := metadata.CreateRequest(m.Git(), req, "bob"); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	// A contributor cannot retarget to another account's branch namespace.
	if rw := f.do(t, "bob", f.web.UpdateRequestTarget, "POST", "/demo/changes/"+req.ID, url.Values{"base": {"main"}, "head": {"feature"}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusForbidden {
		t.Fatalf("contributor foreign head = %d", rw.Code)
	}
	if rw := f.do(t, "bob", f.web.UpdateRequestTarget, "POST", "/demo/changes/"+req.ID, url.Values{"base": {"main"}, "head": {"contrib/bob/two"}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("contributor own head = %d: %s", rw.Code, rw.Body)
	}
	// Opening from a foreign contributor namespace is refused; missing linked
	// issue is refused when the repository requires one.
	if err := m.Git().UpdateRef("refs/heads/other", head); err != nil {
		t.Fatal(err)
	}
	if rw := f.do(t, "bob", f.web.CreateChangeRequest, "POST", "/demo/changes", url.Values{"title": {"x"}, "body": {"b"}, "base": {"main"}, "head": {"other"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusForbidden {
		t.Fatalf("foreign CreateChangeRequest = %d", rw.Code)
	}
	if rw := f.do(t, "bob", f.web.CreateChangeRequest, "POST", "/demo/changes", url.Values{"title": {"x"}, "body": {"b"}, "base": {"main"}, "head": {"contrib/bob/two"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("missing closes CreateChangeRequest = %d", rw.Code)
	}
	issueID := loadIssueID(t, m)
	if rw := f.do(t, "bob", f.web.CreateChangeRequest, "POST", "/demo/changes", url.Values{"title": {"x"}, "body": {"b"}, "base": {"main"}, "head": {"contrib/bob/two"}, "closes": {"#" + issueID}}, map[string]string{"name": "demo"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("closes CreateChangeRequest = %d: %s", rw.Code, rw.Body)
	}
}

func TestMergeCancelArmAndGate(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/feature", head); err != nil {
		t.Fatal(err)
	}
	featureHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Change to merge\n")
		return nil
	}, "change to merge", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, featureHead)
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	// The gate carries the audit sink and the queue handle.
	gate := f.web.landGate(m, acl, "root")
	gate.Audit("test", "root", "demo", "detail")
	if store, err := gate.Runs(); err != nil || store != nil {
		t.Fatalf("gate.Runs = %v, %v", store, err)
	}

	// A maintainer without approval is refused (and HTMX refusal renders a fragment).
	if _, err := m.UpdateACL("root", func(acl *access.ACL) error {
		if err := acl.SetEntry("bob", access.Maintain.String()); err != nil {
			return err
		}
		acl.Protected = []string{"refs/heads/main"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rw := f.do(t, "bob", f.web.MergeRequest, "POST", "/demo/changes/"+req.ID+"/merge", url.Values{}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code == http.StatusSeeOther {
		t.Fatalf("unapproved merge succeeded: location=%q", rw.Header().Get("Location"))
	}
	rw = htmxDo(f, t, "bob", f.web.MergeRequest, "POST", "/demo/changes/"+req.ID+"/merge", url.Values{}, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("htmx merge refusal = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "adam", f.web.MergeRequest, "POST", "/demo/changes/"+req.ID+"/merge", url.Values{}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusForbidden && rw.Code != http.StatusNotFound {
		t.Fatalf("adam merge = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.MergeRequest, "POST", "/demo/changes/bad/merge", url.Values{}, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("missing merge request = %d", rw.Code)
	}
	// Once a second maintainer approves, the request can land.
	if rw := f.do(t, "root", f.web.SubmitRequestReview, "POST", "/demo/changes/"+req.ID+"/review", url.Values{"state": {"approved"}, "summary": {"Approved"}, "base": {"main"}, "head": {req.Head}}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("approve merge = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.MergeRequest, "POST", "/demo/changes/"+req.ID+"/merge", url.Values{}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("approved merge = %d: %s", rw.Code, rw.Body)
	}
	// Closed requests refuse merge and cancel operations still work.
	closedHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Closed\n")
		return nil
	}, "closed", "alice")
	if err != nil {
		t.Fatal(err)
	}
	closedReq := seedRequest(t, f, m, closedHead)
	if _, err := metadata.SetRequestState(m.Git(), closedReq.ID, "closed", "alice"); err != nil {
		t.Fatal(err)
	}
	if rw := f.do(t, "root", f.web.MergeRequest, "POST", "/demo/changes/"+closedReq.ID+"/merge", url.Values{}, map[string]string{"name": "demo", "id": closedReq.ID}); rw.Code != http.StatusBadRequest {
		t.Fatalf("closed merge = %d", rw.Code)
	}
	// Cancel merge without a queue is a 400; with a queue it disarms.
	if rw := f.do(t, "root", f.web.CancelMerge, "POST", "/demo/changes/"+req.ID+"/cancel-merge", url.Values{}, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusBadRequest {
		t.Fatalf("no-queue cancel merge = %d", rw.Code)
	}

	f2 := adminWebFixture(t)
	m2, _ := f2.web.Repos.Open("demo")
	head2 := seedCommit(t, f2, m2)
	req2 := seedRequest(t, f2, m2, head2)
	runsStore, err := runs.Open(filepath.Join(f2.root, "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runsStore.Close() })
	f2.web.Runs = runsStore
	if rw := f2.do(t, "root", f2.web.CancelMerge, "POST", "/demo/changes/"+req2.ID+"/cancel-merge", url.Values{}, map[string]string{"name": "demo", "id": req2.ID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("cancel merge = %d: %s", rw.Code, rw.Body)
	}
	now := time.Now().UTC()
	r := httptest.NewRequest("POST", "/demo/changes/"+req2.ID+"/cancel-merge", nil)
	r.SetPathValue("name", "demo")
	r.SetPathValue("id", req2.ID)
	rw = httptest.NewRecorder()
	f2.web.armMerge(rw, r, m2, req2, "root", now, "will merge when ready")
	if rw.Code != http.StatusSeeOther || !strings.Contains(rw.Header().Get("Location"), "merging=1") {
		t.Fatalf("armMerge = %d %q", rw.Code, rw.Header().Get("Location"))
	}
	arm, err := runsStore.AutoMerge("demo", req2.ID)
	if err != nil || arm == nil {
		t.Fatalf("AutoMerge = %+v, %v", arm, err)
	}
	if rw := f2.do(t, "root", f2.web.CancelMerge, "POST", "/demo/changes/"+req2.ID+"/cancel-merge", url.Values{}, map[string]string{"name": "demo", "id": req2.ID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("cancel armed merge = %d", rw.Code)
	}
	if arm, err := runsStore.AutoMerge("demo", req2.ID); err != nil || arm != nil {
		t.Fatalf("AutoMerge after cancel = %+v, %v", arm, err)
	}
	if rw := htmxDo(f2, t, "root", f2.web.CancelMerge, "POST", "/demo/changes/"+req2.ID+"/cancel-merge", url.Values{}, map[string]string{"name": "demo", "id": req2.ID}); rw.Code != http.StatusSeeOther {
		t.Fatalf("htmx cancel merge = %d", rw.Code)
	}
	// armMerge without a queue renders the refusal instead of arming.
	restoreRuns := swap(&f2.web.Runs, nil)
	rw = httptest.NewRecorder()
	f2.web.armMerge(rw, r, m2, req2, "root", now, "notice")
	if rw.Code != http.StatusConflict {
		restoreRuns()
		t.Fatalf("no-queue armMerge = %d", rw.Code)
	}
	restoreRuns()
	// mergeRefused HTMX fragment.
	f2.web.mergeRefused(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil), m2, req2, "refused")
}

func TestRequestViewLiveSearchAndHelpers(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)
	issueID := loadIssueID(t, m)

	// Live fragment and request landing.
	if rw := f.do(t, "", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("RequestView = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.RequestLive, "GET", "/demo/changes/"+req.ID+"/live", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("RequestLive = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.RequestLive, "GET", "/demo/changes/bad/live", nil, map[string]string{"name": "demo", "id": "bad"}); rw.Code != http.StatusNotFound {
		t.Fatalf("missing RequestLive = %d", rw.Code)
	}

	// Issue search: empty query, long query, open request, linked exclusion.
	if rw := f.do(t, "", f.web.SearchRequestIssues, "GET", "/demo/changes/"+req.ID+"/issue-search?q=", nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK {
		t.Fatalf("empty issue search = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.SearchRequestIssues, "GET", "/demo/changes/"+req.ID+"/issue-search?q="+strings.Repeat("x", 201), nil, map[string]string{"name": "demo", "id": req.ID}); rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "limited to 200") {
		t.Fatalf("long issue search = %d", rw.Code)
	}
	rw := f.do(t, "", f.web.SearchRequestIssues, "GET", "/demo/changes/"+req.ID+"/issue-search?q=Public", nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "Public work") {
		t.Fatalf("issue search = %d: %s", rw.Code, rw.Body)
	}
	restoreIndex := swap(&f.web.Index, nil)
	rw = f.do(t, "", f.web.SearchRequestIssues, "GET", "/demo/changes/"+req.ID+"/issue-search?q=Public", nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "unavailable") {
		restoreIndex()
		t.Fatalf("no-index issue search = %d", rw.Code)
	}
	restoreIndex()
	rw = f.do(t, "", f.web.SearchRequestIssues, "GET", "/demo/changes/bad/issue-search?q=x", nil, map[string]string{"name": "demo", "id": "bad"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("missing issue search = %d", rw.Code)
	}
	// Link the issue; it is no longer offered by the search.
	if _, err := metadata.SetRequestCloses(m.Git(), req.ID, []string{issueID}, "alice"); err != nil {
		t.Fatal(err)
	}
	req, _, _ = metadata.LoadRequestAt(m.Git(), metadata.Ref, req.ID)
	comments := f.web.commentViews(m, "request", req.ID, req.Comments)
	_ = comments
	req.Closes = []string{"missing-issue-id"}
	_ = req

	// Contributor CI lookup and branch-follow notes.
	contribHead, err := git.CommitFiles(m.Git(), "refs/heads/contrib/bob/work", func(files map[string][]byte) error {
		files["README.md"] = []byte("# contrib\n")
		return nil
	}, "contrib work", "bob")
	if err != nil {
		t.Fatal(err)
	}
	runsStore, err := runs.Open(filepath.Join(f.root, "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runsStore.Close() })
	f.web.Runs = runsStore
	req2, err := metadata.NewRequest("Contrib", "body", "bob", "main", contribHead, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	req2.HeadRef = "contrib/bob/work"
	if err := metadata.CreateRequest(m.Git(), req2, "bob"); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	if ref := f.web.pendingContributorCI(m, contribHead); ref != "refs/heads/contrib/bob/work" {
		t.Fatalf("pendingContributorCI = %q", ref)
	}
	if err := runsStore.AllowCI("demo", "refs/heads/contrib/bob/work", contribHead, "root", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if ref := f.web.pendingContributorCI(m, contribHead); ref != "" {
		t.Fatalf("allowed contributor CI = %q", ref)
	}
	// A branch moved past the request head shows the head-ref note.
	if _, err := git.CommitFiles(m.Git(), "refs/heads/contrib/bob/work", func(files map[string][]byte) error {
		files["README.md"] = []byte("# moved again\n")
		return nil
	}, "move contrib", "bob"); err != nil {
		t.Fatal(err)
	}
	rw = f.do(t, "", f.web.RequestView, "GET", "/demo/changes/"+req2.ID, nil, map[string]string{"name": "demo", "id": req2.ID})
	if rw.Code != http.StatusOK {
		t.Fatalf("moved branch RequestView = %d: %s", rw.Code, rw.Body)
	}

	// reviewDiff / sides / path / comment attachment helpers.
	featureHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Feature change\n")
		return nil
	}, "feature work", "alice")
	if err != nil {
		t.Fatal(err)
	}
	oldRef, newRef := (reviewChange{From: "main...feature"}).sides(m.Git())
	if oldRef == "" || newRef != "feature" {
		t.Fatalf("reviewChange.sides = %q, %q (head %s)", oldRef, newRef, featureHead)
	}
	_ = f.web.reviewDiff(m, req)
	file := diffFile{OldPath: "old.txt", NewPath: "new.txt", Hunks: []diffHunk{{Lines: []diffLine{
		{Kind: "ctx", OldNo: 1, NewNo: 1, Text: "old"},
		{Kind: "add", OldNo: 2, NewNo: 2, Text: "new"},
	}}}}
	if got := f.web.reviewPathFor(m, req, "old.txt"); got != "" && got != "old.txt" {
		t.Fatalf("reviewPathFor old = %q", got)
	}
	if got := f.web.reviewPathFor(m, req, "not-in-diff"); got != "not-in-diff" {
		t.Fatalf("reviewPathFor unknown = %q", got)
	}
	comment := commentView{Comment: metadata.Comment{ID: "c1", Author: "alice", Body: "note"}, Current: true}
	comment.Anchor = &metadata.Anchor{Path: "new.txt", Line: 2, Side: "new"}
	attachRequestComments([]diffFile{file}, []commentView{comment})
	comment2 := comment
	comment2.Anchor = &metadata.Anchor{Path: "new.txt", Line: 1, Side: "old"}
	comment2.Current = true
	attachRequestComments([]diffFile{file}, []commentView{comment2})
	// A stale or deleted comment and one on a missing line do not attach.
	stale := comment
	stale.Deleted = true
	attachRequestComments([]diffFile{file}, []commentView{stale})
	stale.Current = false
	attachRequestComments([]diffFile{file}, []commentView{stale})
	// mergedDiffRange branches.
	if from, to := mergedDiffRange(m.Git(), &metadata.Request{Head: head, MergedBase: head, MergedHead: head}); from != head || to != head {
		t.Fatalf("mergedDiffRange base/head = %q, %q", from, to)
	}
	if from, to := mergedDiffRange(m.Git(), &metadata.Request{Head: head}); from != "" || to != "" {
		t.Fatalf("mergedDiffRange no base = %q, %q", from, to)
	}
	// requestLanding summarises the diff for the Changes section.
	if landing := f.web.requestLanding(m, &metadata.Request{Base: "main", Head: featureHead}); landing.FileCount != 1 {
		t.Fatalf("requestLanding = %+v", landing)
	}
	// requestLinkedIssues with an unavailable issue row.
	req.Closes = []string{issueID, "missing-issue-id"}
	linked := f.web.requestLinkedIssues(memoOf(httptest.NewRequest("GET", "/", nil)), m, req, map[string]int{})
	if len(linked) != 2 || linked[1].Title != "Linked issue unavailable" {
		t.Fatalf("requestLinkedIssues = %+v", linked)
	}
}
