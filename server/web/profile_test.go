package web

// Profiles and the account directory. The point of these tests is the visibility
// rule: an account is public, its work is not. The same page must count one
// repository for an anonymous reader and two for somebody who can read both,
// without ever hinting that the second one exists.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/config"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/forge/session"
	"github.com/rodent-software/vole/metadata"
)

// site is a forge with a roster and two repositories: "demo" is readable by
// anybody, "secret" only by alice. Each holds one issue, so a profile's feed
// either names the hidden one or it does not.
type site struct {
	web   *Web
	ident *identity.Store
	acls  *access.Store
}

func newSite(t *testing.T) *site {
	t.Helper()
	root := t.TempDir()
	users := filepath.Join(root, "users.db")
	if err := identity.Init(users); err != nil {
		t.Fatal(err)
	}
	ident, err := identity.Open(users)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ident.Close() })
	ident.AuditPath = filepath.Join(root, "audit.log")

	acls, err := access.Open(users)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { acls.Close() })
	acls.AuditPath = filepath.Join(root, "audit.log")

	ix, err := index.Open(filepath.Join(root, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ix.Close() })

	w, err := New(repo.New(filepath.Join(root, "repos"), "", acls), ix, ident, nil, &config.Config{DataDir: root})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alice", "adam", "bob"} {
		if _, _, err := ident.CreateWithInvite(name, "setup", time.Hour); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	s := &site{web: w, ident: ident, acls: acls}
	s.repo(t, "demo", "alice", true, "Public work")
	s.repo(t, "secret", "alice", false, "Hidden work")
	return s
}

func (s *site) repo(t *testing.T, name, owner string, readableByAnyone bool, issueTitle string) {
	t.Helper()
	m, err := s.web.Repos.Create(name, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	if readableByAnyone {
		acl, err := m.ACL()
		if err != nil {
			t.Fatal(err)
		}
		acl.Default = "read"
		if err := s.acls.Set(m.ID, acl, owner, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.web.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
	iss, err := metadata.NewIssue(issueTitle, "body", "alice", nil, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(m.Git(), iss, owner); err != nil {
		t.Fatal(err)
	}
	if err := s.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
}

// serve calls a handler through a mux, because the handlers read the account name
// from the route pattern. A nil account is an anonymous reader.
func (s *site) serve(t *testing.T, as *identity.Account, path string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /u", s.web.PeoplePage)
	mux.HandleFunc("GET /u/{$}", s.web.PeoplePage)
	mux.HandleFunc("GET /u/{name}", s.web.ProfilePage)
	r := httptest.NewRequest("GET", path, nil)
	if as != nil {
		r = r.WithContext(context.WithValue(r.Context(), principalKey{},
			&principal{account: as, session: &session.Session{}}))
	}
	rw := httptest.NewRecorder()
	mux.ServeHTTP(rw, r)
	return rw
}

func (s *site) account(t *testing.T, name string) *identity.Account {
	t.Helper()
	a, err := s.ident.Find(name)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// TestProfileCountsOnlyWhatTheViewerCanRead is the privacy rule of the page: the
// same account, two viewers, and no sign of the repository the anonymous reader
// cannot open.
func TestProfileCountsOnlyWhatTheViewerCanRead(t *testing.T) {
	t.Parallel()
	s := newSite(t)

	anon := s.serve(t, nil, "/u/alice")
	if anon.Code != http.StatusOK {
		t.Fatalf("anonymous profile = %d: %s", anon.Code, anon.Body)
	}
	body := anon.Body.String()
	if !strings.Contains(body, "Public work") {
		t.Fatalf("the anonymous profile is missing the public issue:\n%s", body)
	}
	if strings.Contains(body, "Hidden work") {
		t.Fatalf("the anonymous profile leaked a private issue:\n%s", body)
	}
	// The page says the numbers are scoped rather than pretending they are total.
	if !strings.Contains(body, "Counted across the repositories you can read.") {
		t.Fatalf("the profile does not say what the numbers cover:\n%s", body)
	}
	// A profile is public, but a scraped roster is not what public has to mean.
	if !strings.Contains(body, `<meta name="robots" content="noindex">`) {
		t.Fatalf("the profile does not ask crawlers to leave it alone:\n%s", body)
	}

	signed := s.serve(t, s.account(t, "alice"), "/u/alice")
	if signed.Code != http.StatusOK {
		t.Fatalf("signed-in profile = %d", signed.Code)
	}
	if !strings.Contains(signed.Body.String(), "Hidden work") {
		t.Fatalf("the owner's profile is missing her own private work:\n%s", signed.Body)
	}
}

func TestProfileOfAnUnknownNameIsNotFound(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	rw := s.serve(t, nil, "/u/nobody")
	if rw.Code != http.StatusNotFound {
		t.Fatalf("unknown name = %d, want 404", rw.Code)
	}
	// The 404 is the one every missing page uses, so it cannot be used to learn
	// that a name is not an account rather than that a page is missing.
	if !strings.Contains(rw.Body.String(), "That page does not exist") {
		t.Fatalf("unknown name rendered the wrong page:\n%s", rw.Body)
	}
}

func TestRetiredProfileStillOpens(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	if _, err := s.ident.Retire("bob", "alice"); err != nil {
		t.Fatal(err)
	}
	rw := s.serve(t, nil, "/u/bob")
	if rw.Code != http.StatusOK {
		t.Fatalf("retired profile = %d", rw.Code)
	}
	if !strings.Contains(rw.Body.String(), "no longer active") {
		t.Fatalf("a retired profile does not say so:\n%s", rw.Body)
	}
}

func TestProfileFilterLinksAndHeading(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	body := s.serve(t, nil, "/u/alice").Body.String()
	for _, want := range []string{
		`href="/u/alice?type=issues"`,
		`href="/u/alice?type=changes"`,
		`href="/u/alice?type=reviews"`,
		`href="/u/alice?type=comments"`,
		"Issues opened",
		"Changes reviewed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("profile is missing %q:\n%s", want, body)
		}
	}
	// The filtered page says which filter is on, so a bookmarked URL is not a
	// mystery.
	filtered := s.serve(t, nil, "/u/alice?type=reviews").Body.String()
	if !strings.Contains(filtered, `class="chip active" href="/u/alice?type=reviews"`) {
		t.Fatalf("the reviews filter is not marked active:\n%s", filtered)
	}
}

func TestPeopleListsEveryAccountAndFilters(t *testing.T) {
	t.Parallel()
	s := newSite(t)

	all := s.serve(t, nil, "/u")
	if all.Code != http.StatusOK {
		t.Fatalf("directory = %d: %s", all.Code, all.Body)
	}
	body := all.Body.String()
	for _, want := range []string{"alice", "adam", "bob", "Everyone with an account here",
		"Counts only include repositories you can read."} {
		if !strings.Contains(body, want) {
			t.Fatalf("directory is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `<meta name="robots" content="noindex">`) == false {
		t.Fatal("the directory does not ask crawlers to leave it alone")
	}

	filtered := s.serve(t, nil, "/u?q=ali").Body.String()
	if !strings.Contains(filtered, "alice") || strings.Contains(filtered, "adam") {
		t.Fatalf("the name filter returned the wrong people:\n%s", filtered)
	}

	empty := s.serve(t, nil, "/u?q=nobody").Body.String()
	if !strings.Contains(empty, "No one matches") {
		t.Fatalf("an empty search has no empty state:\n%s", empty)
	}
}

func TestRetiredAccountsSitApartInTheDirectory(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	if _, err := s.ident.Retire("bob", "alice"); err != nil {
		t.Fatal(err)
	}
	body := s.serve(t, nil, "/u").Body.String()
	retired := strings.Index(body, "No longer active")
	if retired < 0 {
		t.Fatalf("the directory has no retired group:\n%s", body)
	}
	if strings.Index(body, `href="/u/alice"`) > retired {
		t.Fatalf("an active account is listed after the retired group:\n%s", body)
	}
	if strings.Index(body, `href="/u/bob"`) < retired {
		t.Fatalf("a retired account is listed with the active ones:\n%s", body)
	}
}

// TestProfileTotals counts the grouped rows the way the panel and the cards must
// agree on, and drops a release: its actor is a tag's tagger, not a credential.
func TestProfileTotals(t *testing.T) {
	t.Parallel()
	names := map[string]string{"r1": "demo", "r2": "other"}
	counts := []index.ActorCount{
		{RepoID: "r1", Kind: "issue", Type: "open", N: 3},
		{RepoID: "r1", Kind: "issue", Type: "state", State: "closed", N: 4},
		{RepoID: "r1", Kind: "change", Type: "open", N: 2},
		{RepoID: "r1", Kind: "change", Type: "approval", N: 1},
		{RepoID: "r1", Kind: "issue", Type: "comment", N: 5},
		{RepoID: "r1", Kind: "change", Type: "comment", N: 2},
		{RepoID: "r2", Kind: "change", Type: "state", State: "merged", N: 1},
		{RepoID: "r2", Kind: "release", Type: "release", N: 9},
	}
	stats, repos := profileTotals(counts, names)
	if stats.Issues != 3 || stats.Changes != 2 || stats.Reviews != 1 || stats.Comments != 7 {
		t.Fatalf("stats = %+v", stats)
	}
	if len(repos) != 1 || repos[0].Name != "demo" {
		t.Fatalf("repos = %+v, want only demo (other's work is state changes and a release)", repos)
	}
	if repos[0].Issues != 3 || repos[0].Changes != 2 || repos[0].Reviews != 1 || repos[0].Comments != 7 {
		t.Fatalf("demo card = %+v", repos[0])
	}

	// An empty answer is empty, not a zeroed card.
	if stats, repos = profileTotals(nil, names); len(repos) != 0 || stats != (profileStats{}) {
		t.Fatalf("no rows = %+v, %+v", stats, repos)
	}
}

func TestParseProfileFilter(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in       string
		kind     string
		typ      string
		headline string
		query    string
	}{
		{"", "", "", "", ""},
		{"issues", "issue", "", "Issues", "issues"},
		{"changes", "change", "", "Changes", "changes"},
		{"reviews", "", "approval", "Reviews", "reviews"},
		{"comments", "", "comment", "Comments", "comments"},
		// An unknown filter is the whole feed rather than an error, so a stale
		// link still shows something — and keeps nothing in its page links.
		{"everything", "", "", "", ""},
		// The page's spelling is normalised, so `?type=Reviews` still marks the
		// Reviews chip active and pages as `?type=reviews`.
		{"Reviews", "", "approval", "Reviews", "reviews"},
	}
	for _, c := range cases {
		got := parseProfileFilter(c.in)
		if got.kind != c.kind || got.typ != c.typ || got.label != c.headline || got.query != c.query {
			t.Errorf("parseProfileFilter(%q) = %+v", c.in, got)
		}
	}
}

func TestProfileAndPeopleURLsKeepTheFilter(t *testing.T) {
	t.Parallel()
	if got := profileURL("alice", "")(1); got != "/u/alice" {
		t.Fatalf("first page = %q", got)
	}
	// A filtered page keeps the filter the reader chose, in the page's spelling.
	if got := profileURL("alice", "reviews")(2); got != "/u/alice?page=2&type=reviews" {
		t.Fatalf("filtered page = %q", got)
	}
	if got := peopleURL("")(1); got != "/u" {
		t.Fatalf("directory first page = %q", got)
	}
	if got := peopleURL("ali")(2); got != "/u?page=2&q=ali" {
		t.Fatalf("searched page = %q", got)
	}
}

// TestUserRefLinksOnlyAccounts: a name becomes a link only when it belongs to an
// account, so a commit author who never registered and a typo in a mention stay
// text instead of becoming a link that 404s.
func TestUserRefLinksOnlyAccounts(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	w := s.web

	known := w.userRef("alice")
	if !known.Known || known.Href != "/u/alice" || known.Name != "alice" {
		t.Fatalf("known account = %+v", known)
	}
	unknown := w.userRef("someone-who-never-registered")
	if unknown.Known || unknown.Href != "" || unknown.Name != "someone-who-never-registered" {
		t.Fatalf("unknown name = %+v", unknown)
	}
	if empty := w.userRef(""); empty.Known || empty.Name != "" {
		t.Fatalf("empty name = %+v", empty)
	}
}
