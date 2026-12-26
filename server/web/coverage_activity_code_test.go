package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestActivityAndHomePages(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	seedRequest(t, f, m, head)
	if err := m.Git().WriteAnnotatedTag("v1.0.0", head, "Release notes\n", "alice", false); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{
		"/demo/activity",
		"/demo/activity?kind=issue&actor=alice&assignee=alice",
		"/demo/activity?kind=change",
		"/demo/activity?kind=release",
		"/demo/activity?kind=bogus&page=2",
	} {
		if rw := f.do(t, "", f.web.Activity, "GET", target, nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
			t.Fatalf("Activity %s = %d: %s", target, rw.Code, rw.Body)
		}
	}
	if rw := htmxDo(f, t, "", f.web.Activity, "GET", "/demo/activity", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Activity htmx = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Overview, "GET", "/demo", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Overview = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.OverviewRuns, "GET", "/demo/runs/live", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
		t.Fatalf("OverviewRuns without runs store = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.IndexPage, "GET", "/", nil, nil); rw.Code != http.StatusOK {
		t.Fatalf("IndexPage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.IndexPage, "GET", "/?q=public", nil, nil); rw.Code != http.StatusOK {
		t.Fatalf("IndexPage search = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.IndexPage, "GET", "/", nil, nil); rw.Code != http.StatusOK {
		t.Fatalf("IndexPage admin = %d", rw.Code)
	}
	for _, target := range []string{"/-/activity", "/-/activity?kind=issue", "/-/activity?page=2"} {
		if rw := f.do(t, "", f.web.InstanceActivity, "GET", target, nil, nil); rw.Code != http.StatusOK {
			t.Fatalf("InstanceActivity %s = %d: %s", target, rw.Code, rw.Body)
		}
	}

	// The fallback read paths: no index at all, so Activity, Overview and
	// Requests rebuild their feeds from git and metadata.
	fallback := newWebFixture(t)
	fm, err := fallback.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	fallback.web.Index = nil
	if rw := fallback.do(t, "", fallback.web.Activity, "GET", "/demo/activity", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("fallback Activity = %d: %s", rw.Code, rw.Body)
	}
	if rw := fallback.do(t, "", fallback.web.Overview, "GET", "/demo", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("fallback Overview = %d: %s", rw.Code, rw.Body)
	}
	if rw := fallback.do(t, "", fallback.web.Requests, "GET", "/demo/changes", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("fallback Requests = %d: %s", rw.Code, rw.Body)
	}
	_ = fm
}

func TestCodeBrowserAndRepositoryPages(t *testing.T) {
	t.Parallel()
	f := newWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)

	// Source overview and tree pages.
	if rw := f.do(t, "", f.web.Source, "GET", "/demo", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Source = %d: %s", rw.Code, rw.Body)
	}
	if rw := htmxDo(f, t, "", f.web.Source, "GET", "/demo", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Source htmx = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Source, "GET", "/demo?ref=missing", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Source missing ref = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Tree, "GET", "/demo/tree/main", nil, map[string]string{"name": "demo", "ref": "main", "path": ""}); rw.Code != http.StatusOK {
		t.Fatalf("Tree = %d: %s", rw.Code, rw.Body)
	}
	if rw := htmxDo(f, t, "", f.web.Tree, "GET", "/demo/tree/main", nil, map[string]string{"name": "demo", "ref": "main", "path": ""}); rw.Code != http.StatusOK {
		t.Fatalf("Tree htmx = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Tree, "GET", "/demo/tree/main/dir", nil, map[string]string{"name": "demo", "ref": "main", "path": "dir"}); rw.Code != http.StatusOK {
		t.Fatalf("Tree dir = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Tree, "GET", "/demo/tree/missing", nil, map[string]string{"name": "demo", "ref": "missing", "path": ""}); rw.Code != http.StatusNotFound {
		t.Fatalf("Tree missing ref = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Tree, "GET", "/demo/tree/main/../x", nil, map[string]string{"name": "demo", "ref": "main", "path": "../x"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("Tree bad path = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Blob, "GET", "/demo/blob/main/README.md", nil, map[string]string{"name": "demo", "ref": "main", "path": "README.md"}); rw.Code != http.StatusOK {
		t.Fatalf("Blob = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.Raw, "GET", "/demo/raw/main/README.md", nil, map[string]string{"name": "demo", "ref": "main", "path": "README.md"}); rw.Code != http.StatusOK {
		t.Fatalf("Raw = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Blob, "GET", "/demo/blob/main/missing", nil, map[string]string{"name": "demo", "ref": "main", "path": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("Blob missing = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Blob, "GET", "/demo/blob/main/../x", nil, map[string]string{"name": "demo", "ref": "main", "path": "../x"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("Blob bad path = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Blob, "GET", "/demo/blob/main/README.md", nil, map[string]string{"name": "demo", "ref": "main", "path": "README.md"}); rw.Code != http.StatusOK {
		t.Fatalf("Blob again = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Commits, "GET", "/demo/commits/main", nil, map[string]string{"name": "demo", "ref": "main"}); rw.Code != http.StatusOK {
		t.Fatalf("Commits = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.Commits, "GET", "/demo/commits/missing", nil, map[string]string{"name": "demo", "ref": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("Commits missing = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.CommitView, "GET", "/demo/commit/"+head, nil, map[string]string{"name": "demo", "sha": head, "path": ""}); rw.Code != http.StatusOK {
		t.Fatalf("CommitView = %d: %s", rw.Code, rw.Body)
	}
	if rw := htmxDo(f, t, "", f.web.CommitView, "GET", "/demo/commit/"+head, nil, map[string]string{"name": "demo", "sha": head, "path": ""}); rw.Code != http.StatusOK {
		t.Fatalf("CommitView htmx = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.CommitView, "GET", "/demo/commit/"+head+"/README.md", nil, map[string]string{"name": "demo", "sha": head, "path": "README.md"}); rw.Code != http.StatusOK {
		t.Fatalf("CommitView path = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.CommitView, "GET", "/demo/commit/missing", nil, map[string]string{"name": "demo", "sha": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("CommitView missing = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.CommitView, "GET", "/demo/commit/"+head+"/missing", nil, map[string]string{"name": "demo", "sha": head, "path": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("CommitView missing path = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Compare, "GET", "/demo/compare", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Compare empty = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.Compare, "GET", "/demo/compare?base=main&head=main", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Compare main = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Compare, "GET", "/demo/compare/main...main", nil, map[string]string{"name": "demo", "range": "main...main"}); rw.Code != http.StatusOK {
		t.Fatalf("Compare range = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Compare, "GET", "/demo/compare?base=main&head=missing", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("Compare bad rev = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.FileHistory, "GET", "/demo/history/main/README.md", nil, map[string]string{"name": "demo", "ref": "main", "path": "README.md"}); rw.Code != http.StatusOK {
		t.Fatalf("FileHistory = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.FileHistory, "GET", "/demo/history/main/missing", nil, map[string]string{"name": "demo", "ref": "main", "path": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("FileHistory missing = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.FileHistory, "GET", "/demo/history/main/../x", nil, map[string]string{"name": "demo", "ref": "main", "path": "../x"}); rw.Code != http.StatusNotFound {
		t.Fatalf("FileHistory bad path = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.Blame, "GET", "/demo/blame/main/README.md", nil, map[string]string{"name": "demo", "ref": "main", "path": "README.md"}); rw.Code != http.StatusOK {
		t.Fatalf("Blame = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.Blame, "GET", "/demo/blame/main/missing", nil, map[string]string{"name": "demo", "ref": "main", "path": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("Blame missing = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.PreviewMarkdown, "POST", "/demo/markdown/preview", url.Values{"body": {"**bold** <script>x</script>"}, "base": {"/demo/issues/01ABC"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusOK || strings.Contains(rw.Body.String(), "<script>") {
		t.Fatalf("PreviewMarkdown = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.PreviewMarkdown, "POST", "/demo/markdown/preview", url.Values{"body": {"_hi_"}, "base": {"https://evil.test/x"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("PreviewMarkdown bad base = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.PreviewAccountBio, "POST", "/-/account/bio/preview", url.Values{"body": {"Hello **bio**"}}, nil); rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "<strong>bio</strong>") {
		t.Fatalf("PreviewAccountBio = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.PreviewAccountBio, "POST", "/-/account/bio/preview", url.Values{"body": {"x"}}, nil); rw.Code == http.StatusOK {
		t.Fatal("anonymous PreviewAccountBio rendered")
	}
	if rw := f.do(t, "", f.web.LocksPage, "GET", "/demo/locks", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("LocksPage = %d: %s", rw.Code, rw.Body)
	}
}
