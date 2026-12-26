package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/secret"
	"rodent.software/vole/forge/session"
	"rodent.software/vole/metadata"
)

type webFixture struct {
	*site
	sessions     *session.Store
	acct         *identity.Account
	session      *session.Session
	sessionCache map[string]*session.Session
}

func newWebFixture(t *testing.T) *webFixture {
	t.Helper()
	s := newSite(t)
	sessions, err := session.Open(s.users)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sessions.Close() })
	sessions.AuditPath = filepath.Join(s.root, "audit.log")
	s.web.Sessions = sessions
	sess, err := sessions.Create("alice", nil, "web-more-test")
	if err != nil {
		t.Fatal(err)
	}
	f := &webFixture{site: s, sessions: sessions, session: sess}
	f.acct = f.site.account(t, "alice")
	return f
}

func (f *webFixture) requestFor(t *testing.T, who string, method, target string, form url.Values) *http.Request {
	t.Helper()
	var body *strings.Reader
	if form == nil {
		form = url.Values{}
	}
	if who != "" {
		form.Set("csrf", f.session.CSRF)
	}
	body = strings.NewReader(form.Encode())
	r := httptest.NewRequest(method, target, body)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if who != "" {
		acct := f.account(t, who)
		sess := f.session
		if who != "alice" {
			created, err := f.sessions.Create(who, nil, "web-more-test")
			if err != nil {
				t.Fatal(err)
			}
			sess = created
			form.Set("csrf", sess.CSRF)
			r.Body = http.NoBody
			encoded := form.Encode()
			r = httptest.NewRequest(method, target, strings.NewReader(encoded))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, &principal{account: acct, session: sess}))
	}
	return r
}

func (f *webFixture) do(t *testing.T, who string, handler http.HandlerFunc, method, target string, form url.Values, values map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := f.requestFor(t, who, method, target, form)
	for k, v := range values {
		r.SetPathValue(k, v)
	}
	rw := httptest.NewRecorder()
	handler(rw, r)
	return rw
}

func (f *webFixture) account(t *testing.T, name string) *identity.Account {
	t.Helper()
	return f.site.account(t, name)
}

func TestWebIssueWriteLifecycle(t *testing.T) {
	t.Parallel()
	f := newWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	// Anonymous attempts redirect to login instead of touching metadata.
	anon := f.do(t, "", f.web.CreateIssue, "POST", "/demo/issues", url.Values{"title": {"no"}}, map[string]string{"name": "demo"})
	if anon.Code != http.StatusSeeOther || !strings.HasPrefix(anon.Header().Get("Location"), "/-/login") {
		t.Fatalf("anonymous create = %d %q", anon.Code, anon.Header().Get("Location"))
	}
	// A missing CSRF token is refused after parsing.
	noCSRF := f.do(t, "", f.web.CreateIssue, "POST", "/demo/issues", url.Values{"title": {"no"}}, map[string]string{"name": "demo"})
	if noCSRF.Code != http.StatusSeeOther {
		t.Fatalf("anonymous no-csrf create = %d", noCSRF.Code)
	}
	badForm := url.Values{"title": {"First issue"}, "csrf": {"wrong"}}
	r := httptest.NewRequest("POST", "/demo/issues", strings.NewReader(badForm.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.SetPathValue("name", "demo")
	r = r.WithContext(context.WithValue(r.Context(), principalKey{}, &principal{account: f.acct, session: f.session}))
	badCSRF := httptest.NewRecorder()
	f.web.CreateIssue(badCSRF, r)
	if badCSRF.Code != http.StatusForbidden {
		t.Fatalf("wrong CSRF create = %d %s", badCSRF.Code, badCSRF.Body)
	}
	created := f.do(t, "alice", f.web.CreateIssue, "POST", "/demo/issues", url.Values{"title": {"First issue"}, "body": {"**body**"}, "label": {"bug", "docs"}, "assignee": {"alice"}}, map[string]string{"name": "demo"})
	if created.Code != http.StatusSeeOther {
		t.Fatalf("create issue = %d: %s", created.Code, created.Body)
	}
	location := created.Header().Get("Location")
	if !strings.HasPrefix(location, "/demo/issues/") {
		t.Fatalf("create issue location = %q", location)
	}
	id := strings.TrimPrefix(location, "/demo/issues/")
	issue, found, err := metadata.LoadIssueAt(m.Git(), metadata.Ref, id)
	if err != nil || !found {
		t.Fatalf("load created issue = %+v, %v, %v", issue, found, err)
	}
	if issue.Title != "First issue" || issue.Author != "alice" || !slices.Contains(issue.Labels, "bug") || !slices.Contains(issue.Assignees, "alice") {
		t.Fatalf("created issue = %+v", issue)
	}
	// Missing title fails before writing.
	empty := f.do(t, "alice", f.web.CreateIssue, "POST", "/demo/issues", url.Values{"title": {"  "}}, map[string]string{"name": "demo"})
	if empty.Code != http.StatusBadRequest {
		t.Fatalf("empty issue title = %d", empty.Code)
	}
	// Labels are replaced and an unauthorized account is refused.
	labels := f.do(t, "alice", f.web.SetIssueLabels, "POST", "/demo/issues/"+id, url.Values{"label": {"help"}}, map[string]string{"name": "demo", "id": id})
	if labels.Code != http.StatusSeeOther {
		t.Fatalf("set labels = %d: %s", labels.Code, labels.Body)
	}
	issue, _, _ = metadata.LoadIssueAt(m.Git(), metadata.Ref, id)
	if !slices.Equal(issue.Labels, []string{"help"}) {
		t.Fatalf("labels = %v", issue.Labels)
	}
	bobLabels := f.do(t, "bob", f.web.SetIssueLabels, "POST", "/demo/issues/"+id, url.Values{"label": {"bad"}}, map[string]string{"name": "demo", "id": id})
	if bobLabels.Code != http.StatusForbidden {
		t.Fatalf("bob set labels = %d", bobLabels.Code)
	}
	assignees := f.do(t, "alice", f.web.SetIssueAssignees, "POST", "/demo/issues/"+id, url.Values{"assignee": {"bob"}}, map[string]string{"name": "demo", "id": id})
	if assignees.Code != http.StatusSeeOther {
		t.Fatalf("set assignees = %d: %s", assignees.Code, assignees.Body)
	}
	issue, _, _ = metadata.LoadIssueAt(m.Git(), metadata.Ref, id)
	if !slices.Equal(issue.Assignees, []string{"bob"}) {
		t.Fatalf("assignees = %v", issue.Assignees)
	}
	// Closing and reopening, plus comment add/edit/delete.
	state := f.do(t, "alice", f.web.ChangeIssueState, "POST", "/demo/issues/"+id, url.Values{"state": {"closed"}}, map[string]string{"name": "demo", "id": id})
	if state.Code != http.StatusSeeOther {
		t.Fatalf("close issue = %d: %s", state.Code, state.Body)
	}
	issue, _, _ = metadata.LoadIssueAt(m.Git(), metadata.Ref, id)
	if issue.State != "closed" {
		t.Fatalf("issue state = %q", issue.State)
	}
	reopen := f.do(t, "alice", f.web.ChangeIssueState, "POST", "/demo/issues/"+id, url.Values{"state": {"open"}}, map[string]string{"name": "demo", "id": id})
	if reopen.Code != http.StatusSeeOther {
		t.Fatalf("reopen issue = %d", reopen.Code)
	}
	invalid := f.do(t, "alice", f.web.ChangeIssueState, "POST", "/demo/issues/"+id, url.Values{"state": {"merged"}}, map[string]string{"name": "demo", "id": id})
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid issue state = %d", invalid.Code)
	}
	comment := f.do(t, "alice", f.web.AddIssueComment, "POST", "/demo/issues/"+id, url.Values{"body": {"a comment"}}, map[string]string{"name": "demo", "id": id})
	if comment.Code != http.StatusSeeOther {
		t.Fatalf("add comment = %d: %s", comment.Code, comment.Body)
	}
	issue, _, _ = metadata.LoadIssueAt(m.Git(), metadata.Ref, id)
	if len(issue.Comments) != 1 || strings.TrimSpace(issue.Comments[0].Body) != "a comment" {
		t.Fatalf("comments = %+v", issue.Comments)
	}
	cid := issue.Comments[0].ID
	edited := f.do(t, "alice", f.web.EditIssueComment, "POST", "/demo/issues/"+id, url.Values{"body": {"edited"}}, map[string]string{"name": "demo", "id": id, "comment": cid})
	if edited.Code != http.StatusSeeOther {
		t.Fatalf("edit comment = %d: %s", edited.Code, edited.Body)
	}
	deleted := f.do(t, "alice", f.web.DeleteIssueComment, "POST", "/demo/issues/"+id, url.Values{}, map[string]string{"name": "demo", "id": id, "comment": cid})
	if deleted.Code != http.StatusSeeOther {
		t.Fatalf("delete comment = %d: %s", deleted.Code, deleted.Body)
	}
	issue, _, _ = metadata.LoadIssueAt(m.Git(), metadata.Ref, id)
	if len(issue.Comments) != 1 || !issue.Comments[0].Deleted || strings.TrimSpace(issue.Comments[0].Body) != "" {
		t.Fatalf("comments after delete = %+v", issue.Comments)
	}
}

func TestWebSettingsSecretsAndAccessWrites(t *testing.T) {
	t.Parallel()
	f := newWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	page := f.do(t, "alice", f.web.SettingsPage, "GET", "/demo/settings", nil, map[string]string{"name": "demo"})
	if page.Code != http.StatusOK {
		t.Fatalf("settings page = %d", page.Code)
	}
	view := f.do(t, "alice", f.web.SettingsPage, "GET", "/demo/settings?tab=access", nil, map[string]string{"name": "demo"})
	if view.Code != http.StatusOK {
		t.Fatalf("settings access tab = %d", view.Code)
	}
	// Description and visibility are repository-admin writes.
	saved := f.do(t, "alice", f.web.SaveSettings, "POST", "/demo/settings", url.Values{
		"description": {"A new description"}, "default_branch": {"main"}, "visibility": {"private"},
	}, map[string]string{"name": "demo"})
	if saved.Code != http.StatusSeeOther {
		t.Fatalf("save settings = %d: %s", saved.Code, saved.Body)
	}
	updated, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Description != "A new description" {
		t.Fatalf("description = %q", updated.Description)
	}
	acl, err := updated.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if acl.Can("", access.Read) {
		t.Fatal("private visibility did not remove the anonymous read rule")
	}
	badVis := f.do(t, "alice", f.web.SaveSettings, "POST", "/demo/settings", url.Values{
		"description": {"x"}, "default_branch": {"main"}, "visibility": {"secret"},
	}, map[string]string{"name": "demo"})
	if badVis.Code != http.StatusBadRequest {
		t.Fatalf("invalid visibility = %d", badVis.Code)
	}
	notAdmin := f.do(t, "bob", f.web.SaveSettings, "POST", "/demo/settings", url.Values{
		"description": {"x"}, "default_branch": {"main"}, "visibility": {"public"},
	}, map[string]string{"name": "demo"})
	if notAdmin.Code != http.StatusNotFound {
		t.Fatalf("non-admin settings write = %d", notAdmin.Code)
	}
	// Secrets are write-only and never rendered back.
	store, err := secret.Open(filepath.Join(f.root, "secrets.db"), filepath.Join(f.root, "secrets.key"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.AuditPath = filepath.Join(f.root, "audit.log")
	f.web.Secrets = store
	secretSaved := f.do(t, "alice", f.web.SaveSecret, "POST", "/demo/settings", url.Values{
		"secret_name": {"DEPLOY_KEY"}, "secret_value": {"a\r\nb"},
	}, map[string]string{"name": "demo"})
	if secretSaved.Code != http.StatusSeeOther {
		body := secretSaved.Body.String()
		if i := strings.Index(body, `class="flash bad"`); i >= 0 {
			body = body[i:]
		} else if len(body) > 400 {
			body = body[len(body)-400:]
		}
		t.Fatalf("save secret = %d: %s", secretSaved.Code, body)
	}
	infos, err := store.List(m.ID)
	if err != nil || len(infos) != 1 || infos[0].Name != "DEPLOY_KEY" || infos[0].Version != 1 {
		t.Fatalf("secrets = %+v, %v", infos, err)
	}
	if value, _, err := store.Read(m.ID, "DEPLOY_KEY", "web", "test"); err != nil || value != "a\nb" {
		t.Fatalf("saved secret value = %q, %v", value, err)
	}
	badSecret := f.do(t, "alice", f.web.SaveSecret, "POST", "/demo/settings", url.Values{
		"secret_name": {"bad name"}, "secret_value": {"x"},
	}, map[string]string{"name": "demo"})
	if badSecret.Code != http.StatusBadRequest {
		t.Fatalf("invalid secret name = %d", badSecret.Code)
	}
	deleted := f.do(t, "alice", f.web.DeleteSecret, "POST", "/demo/settings", url.Values{"secret_name": {"DEPLOY_KEY"}}, map[string]string{"name": "demo"})
	if deleted.Code != http.StatusSeeOther {
		t.Fatalf("delete secret = %d: %s", deleted.Code, deleted.Body)
	}
	infos, err = store.List(m.ID)
	if err != nil || len(infos) != 0 {
		t.Fatalf("secrets after delete = %+v, %v", infos, err)
	}
}

func TestWebSitemapsRobotsAndSearch(t *testing.T) {
	t.Parallel()
	f := newWebFixture(t)
	robots := f.do(t, "", f.web.Robots, "GET", "/robots.txt", nil, nil)
	if robots.Code != http.StatusOK || !strings.Contains(robots.Body.String(), "Sitemap:") || !strings.Contains(robots.Body.String(), "Disallow: /-/admin") {
		t.Fatalf("robots = %d:\n%s", robots.Code, robots.Body)
	}
	idxMap := f.do(t, "", f.web.SitemapIndex, "GET", "/sitemap.xml", nil, nil)
	if idxMap.Code != http.StatusOK || !strings.Contains(idxMap.Header().Get("Content-Type"), "xml") {
		t.Fatalf("sitemap index = %d %q", idxMap.Code, idxMap.Header().Get("Content-Type"))
	}
	body := idxMap.Body.String()
	if !strings.Contains(body, "/demo/sitemap.xml") || !strings.Contains(body, "/sitemap-pages.xml") || strings.Contains(body, "/secret/sitemap.xml") {
		t.Fatalf("sitemap index body:\n%s", body)
	}
	pages := f.do(t, "", f.web.SitemapPages, "GET", "/sitemap-pages.xml", nil, nil)
	if pages.Code != http.StatusOK || !strings.Contains(pages.Body.String(), "/-/repos") {
		t.Fatalf("sitemap pages = %d:\n%s", pages.Code, pages.Body)
	}
	demoMap := f.do(t, "", f.web.RepoSitemap, "GET", "/demo/sitemap.xml", nil, map[string]string{"name": "demo"})
	if demoMap.Code != http.StatusOK || !strings.Contains(demoMap.Body.String(), "/demo/issues") || !strings.Contains(demoMap.Body.String(), "/demo/releases") {
		t.Fatalf("demo sitemap = %d:\n%s", demoMap.Code, demoMap.Body)
	}
	privateMap := f.do(t, "", f.web.RepoSitemap, "GET", "/secret/sitemap.xml", nil, map[string]string{"name": "secret"})
	if privateMap.Code != http.StatusNotFound {
		t.Fatalf("private sitemap = %d", privateMap.Code)
	}
	// The palette requires the HTMX header and is scoped to readable repositories.
	noHTMX := f.do(t, "", f.web.SearchPalette, "GET", "/search/palette?q=Public", nil, nil)
	if noHTMX.Code != http.StatusFound || noHTMX.Header().Get("Location") != "/" {
		t.Fatalf("palette without htmx = %d %q", noHTMX.Code, noHTMX.Header().Get("Location"))
	}
	palette := httptest.NewRequest("GET", "/search/palette?q=Public", nil)
	palette.Header.Set("HX-Request", "true")
	rw := httptest.NewRecorder()
	f.web.SearchPalette(rw, palette)
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "Public work") || strings.Contains(rw.Body.String(), "Hidden work") {
		t.Fatalf("palette = %d:\n%s", rw.Code, rw.Body)
	}
	// Helpers render search results for every entity kind.
	for _, tc := range []struct{ kind, want string }{
		{index.KindIssue, "Issue"}, {index.KindRequest, "Change"},
		{"issue_comment", "Comment on an issue"}, {"request_comment", "Comment on a change"},
		{"other", "Result"},
	} {
		if got := searchKindLabel(tc.kind); got != tc.want {
			t.Errorf("searchKindLabel(%q) = %q, want %q", tc.kind, got, tc.want)
		}
	}
	if got := searchSnippet("a <b> \x01match\x02"); got != "a &lt;b&gt; <mark>match</mark>" {
		t.Fatalf("searchSnippet = %q", got)
	}
	if got := searchSnippet(""); got != "" {
		t.Fatalf("empty searchSnippet = %q", got)
	}
	for _, tc := range []struct {
		result index.SearchResult
		url    string
	}{
		{index.SearchResult{Kind: index.KindIssue, ID: "01I"}, "/demo/issues/01I"},
		{index.SearchResult{Kind: index.KindRequest, ID: "01R"}, "/demo/changes/01R"},
		{index.SearchResult{Kind: index.KindIssueComment, ParentID: "01I", ID: "01C"}, "/demo/issues/01I#c-01C"},
		{index.SearchResult{Kind: index.KindRequestComment, ParentID: "01R", ID: "01C"}, "/demo/changes/01R#c-01C"},
		{index.SearchResult{Kind: "other"}, "/demo"},
	} {
		if got := searchResultURL("demo", tc.result); got != tc.url {
			t.Errorf("searchResultURL(%q) = %q, want %q", tc.result.Kind, got, tc.url)
		}
	}
}

func TestWebReleaseAndChannelHelpers(t *testing.T) {
	t.Parallel()
	if got := channelNamePhrase([]string{"stable"}); got != "Channel stable targets" {
		t.Fatalf("single channel phrase = %q", got)
	}
	if got := channelNamePhrase([]string{"stable", "beta"}); got != "Channels stable and beta target" {
		t.Fatalf("multiple channel phrase = %q", got)
	}
	s := newSite(t)
	w := s.web
	m, err := w.Repos.Meta("demo")
	if err != nil {
		t.Fatal(err)
	}
	if msg := w.releaseRefusal(m, git.Tag{Name: "v1", Annotated: false}); !strings.Contains(msg, "Lightweight") {
		t.Fatalf("lightweight refusal = %q", msg)
	}
	if msg := w.releaseRefusal(m, git.Tag{Name: "v1", Annotated: true}); msg != "" {
		t.Fatalf("annotated refusal = %q", msg)
	}
	if channelTargetFromTag(git.Tag{Name: "v1", Annotated: true, OID: "abc"}, channel.Channel{Release: "v1", ReleaseObject: "abc"}) != true {
		t.Fatal("annotated target did not match")
	}
	if channelTargetFromTag(git.Tag{Name: "v1", Annotated: false, OID: "abc"}, channel.Channel{Release: "v1", ReleaseObject: "abc"}) {
		t.Fatal("lightweight target matched")
	}
}

func TestSettingsHelpers(t *testing.T) {
	t.Parallel()
	ctx := &settingsContext{repoAdmin: true}
	tab, tabs := settingsTabFor("access", ctx)
	if tab != "general" || len(tabs) != 2 {
		t.Fatalf("repo admin tabs = %q %+v", tab, tabs)
	}
	ctx = &settingsContext{instanceAdmin: true, canMaintain: true, repoAdmin: true}
	tab, tabs = settingsTabFor("secrets", ctx)
	if tab != "secrets" || len(tabs) != 4 {
		t.Fatalf("instance admin tabs = %q %+v", tab, tabs)
	}
	if got := settingsSubtitle("access"); !strings.Contains(got, "protected branch") {
		t.Fatalf("access subtitle = %q", got)
	}
	if got := settingsSubtitle("secrets"); !strings.Contains(got, "values") {
		t.Fatalf("secrets subtitle = %q", got)
	}
	if got := settingsSubtitle("danger"); !strings.Contains(got, "Rename") {
		t.Fatalf("danger subtitle = %q", got)
	}
	if got := settingsSubtitle("general"); !strings.Contains(got, "appears") {
		t.Fatalf("general subtitle = %q", got)
	}
	if got := sentence("  lower case"); got != "Lower case" {
		t.Fatalf("sentence = %q", got)
	}
	if got := sentence(""); got != "" {
		t.Fatalf("empty sentence = %q", got)
	}
	for _, raw := range []string{"  Alpha ", "beta,gamma", "alpha beta"} {
		got := normalizeLabelSet([]string{raw})
		if len(got) == 0 {
			t.Errorf("normalizeLabelSet(%q) empty", raw)
		}
	}
}
