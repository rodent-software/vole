package web

// Profiles and the account directory. The point of these tests is the visibility
// rule: an account is public, its work is not. The same page must count one
// repository for an anonymous reader and two for somebody who can read both,
// without ever hinting that the second one exists.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/forge/session"
	"rodent.software/vole/metadata"
)

// site is a forge with a roster and two repositories: "demo" is readable by
// anybody, "secret" only by alice. Each holds one issue, so a profile's feed
// either names the hidden one or it does not.
type site struct {
	web   *Web
	ident *identity.Store
	acls  *access.Store
	root  string
	users string
}

func newSite(t *testing.T) *site {
	t.Helper()
	root := t.TempDir()
	users := filepath.Join(root, "instance.db")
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
	s := &site{web: w, ident: ident, acls: acls, root: root, users: users}
	s.repo(t, "demo", "alice", true, "Public work")
	s.repo(t, "secret", "alice", false, "Hidden work")
	return s
}

func (s *site) repo(t *testing.T, name, owner string, readableByAnyone bool, issueTitle string) {
	t.Helper()
	m, err := s.web.Repos.Create(name, repo.CreateOptions{Owner: owner})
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
	mux.HandleFunc("GET /-/u", s.web.PeoplePage)
	mux.HandleFunc("GET /-/u/{$}", s.web.PeoplePage)
	mux.HandleFunc("GET /-/u/{name}", s.web.ProfilePage)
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

	anon := s.serve(t, nil, "/-/u/alice")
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

	signed := s.serve(t, s.account(t, "alice"), "/-/u/alice")
	if signed.Code != http.StatusOK {
		t.Fatalf("signed-in profile = %d", signed.Code)
	}
	if !strings.Contains(signed.Body.String(), "Hidden work") {
		t.Fatalf("the owner's profile is missing her own private work:\n%s", signed.Body)
	}
}

// A profile's tabs separate the account's introduction, its repositories, and
// its full feed. The bio is rendered as sanitized Markdown with account mentions
// linked, and old ?type= and ?page= links open the Activity tab instead of
// silently turning into an overview.
func TestProfileTabsAndBioSection(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	if _, err := s.ident.SetBio("alice", "Works on **voles** with @bob.", "alice"); err != nil {
		t.Fatal(err)
	}

	overview := s.serve(t, nil, "/-/u/alice").Body.String()
	for _, want := range []string{
		`aria-label="Profile"`,
		`href="/-/u/alice?tab=repositories"`,
		`href="/-/u/alice?tab=activity"`,
		`class="active" href="/-/u/alice" aria-current="page"`,
		`<strong>voles</strong>`,
		`href="/-/u/bob"`,
		`>@bob</a>`,
		"Recent activity",
		`href="/-/u/alice?tab=activity">all activity</a>`,
	} {
		if !strings.Contains(overview, want) {
			t.Fatalf("overview is missing %q:\n%s", want, overview)
		}
	}
	if strings.Contains(overview, `class="profile-repos"`) || strings.Contains(overview, `class="chips"`) {
		t.Fatalf("the overview shows another tab's body:\n%s", overview)
	}

	repos := s.serve(t, nil, "/-/u/alice?tab=repositories").Body.String()
	for _, want := range []string{
		`class="profile-repos"`,
		`href="/demo"`,
		`class="active" href="/-/u/alice?tab=repositories" aria-current="page"`,
	} {
		if !strings.Contains(repos, want) {
			t.Fatalf("repositories tab is missing %q:\n%s", want, repos)
		}
	}
	if strings.Contains(repos, "Recent activity") || strings.Contains(repos, `class="chips"`) {
		t.Fatalf("the repositories tab shows another tab's body:\n%s", repos)
	}

	activity := s.serve(t, nil, "/-/u/alice?tab=activity").Body.String()
	for _, want := range []string{
		`class="chips"`,
		"Public work",
		`class="active" href="/-/u/alice?tab=activity" aria-current="page"`,
	} {
		if !strings.Contains(activity, want) {
			t.Fatalf("activity tab is missing %q:\n%s", want, activity)
		}
	}

	filtered := s.serve(t, nil, "/-/u/alice?type=reviews").Body.String()
	if !strings.Contains(filtered, `class="active" href="/-/u/alice?tab=activity" aria-current="page"`) ||
		!strings.Contains(filtered, `class="chip active" href="/-/u/alice?type=reviews"`) {
		t.Fatalf("a filtered link did not open the Activity tab:\n%s", filtered)
	}
	legacyPage := s.serve(t, nil, "/-/u/alice?page=2").Body.String()
	if !strings.Contains(legacyPage, `class="chips"`) {
		t.Fatalf("an old ?page= link did not open the Activity tab:\n%s", legacyPage)
	}

	// Bad HTML in a bio is still untrusted text at the render boundary.
	if _, err := s.ident.SetBio("alice", "Hello <script>alert(1)</script>", "alice"); err != nil {
		t.Fatal(err)
	}
	raw := s.serve(t, nil, "/-/u/alice").Body.String()
	if strings.Contains(raw, "<script>alert(1)</script>") {
		t.Fatalf("profile bio emitted a script tag:\n%s", raw)
	}
}

func TestParseProfileTab(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw, typ string
		page     int
		want     string
	}{
		{"", "", 1, "overview"},
		{"overview", "", 1, "overview"},
		{"repositories", "", 1, "repositories"},
		{"activity", "", 1, "activity"},
		// Old feed links and filtered links still open the feed.
		{"", "reviews", 1, "activity"},
		{"", "", 2, "activity"},
		{"bogus", "issues", 1, "activity"},
		{"bogus", "", 1, "overview"},
	}
	for _, c := range cases {
		if got := parseProfileTab(c.raw, c.typ, c.page); got != c.want {
			t.Errorf("parseProfileTab(%q, %q, %d) = %q, want %q", c.raw, c.typ, c.page, got, c.want)
		}
	}
}

func TestProfileOfAnUnknownNameIsNotFound(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	rw := s.serve(t, nil, "/-/u/nobody")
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
	rw := s.serve(t, nil, "/-/u/bob")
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
	body := s.serve(t, nil, "/-/u/alice").Body.String()
	for _, want := range []string{
		`href="/-/u/alice?type=issues"`,
		`href="/-/u/alice?type=changes"`,
		`href="/-/u/alice?type=reviews"`,
		`href="/-/u/alice?type=comments"`,
		"Issues opened",
		"Changes reviewed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("profile is missing %q:\n%s", want, body)
		}
	}
	// The filtered page says which filter is on, so a bookmarked URL is not a
	// mystery.
	filtered := s.serve(t, nil, "/-/u/alice?type=reviews").Body.String()
	if !strings.Contains(filtered, `class="chip active" href="/-/u/alice?type=reviews"`) {
		t.Fatalf("the reviews filter is not marked active:\n%s", filtered)
	}
}

func TestPeopleListsEveryAccountAndFilters(t *testing.T) {
	t.Parallel()
	s := newSite(t)

	all := s.serve(t, nil, "/-/u")
	if all.Code != http.StatusOK {
		t.Fatalf("directory = %d: %s", all.Code, all.Body)
	}
	body := all.Body.String()
	for _, want := range []string{"alice", "adam", "bob", "Accounts here, and what they have been working on.",
		"Counts only include repositories you can read."} {
		if !strings.Contains(body, want) {
			t.Fatalf("directory is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `<meta name="robots" content="noindex">`) == false {
		t.Fatal("the directory does not ask crawlers to leave it alone")
	}

	filtered := s.serve(t, nil, "/-/u?q=ali").Body.String()
	if !strings.Contains(filtered, "alice") || strings.Contains(filtered, "adam") {
		t.Fatalf("the name filter returned the wrong people:\n%s", filtered)
	}

	empty := s.serve(t, nil, "/-/u?q=nobody").Body.String()
	if !strings.Contains(empty, "No one matches") {
		t.Fatalf("an empty search has no empty state:\n%s", empty)
	}
}

// The directory hides retired accounts by default, marks them when the All or
// Retired filter includes them, and keeps the status chips as the way to ask.
func TestRetiredAccountsAreHiddenByDefaultAndFilterable(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	if _, err := s.ident.Retire("bob", "alice"); err != nil {
		t.Fatal(err)
	}

	defaultView := s.serve(t, nil, "/-/u").Body.String()
	if strings.Contains(defaultView, `href="/-/u/bob"`) || !strings.Contains(defaultView, `href="/-/u/alice"`) {
		t.Fatalf("the default directory did not hide the retired account:\n%s", defaultView)
	}

	all := s.serve(t, nil, "/-/u?status=all").Body.String()
	if !strings.Contains(all, `href="/-/u/bob"`) || !strings.Contains(all, `class="state retired"`) {
		t.Fatalf("the all filter did not mark the retired account:\n%s", all)
	}

	active := s.serve(t, nil, "/-/u?status=active").Body.String()
	if strings.Contains(active, `href="/-/u/bob"`) {
		t.Fatalf("the active filter kept a retired account:\n%s", active)
	}
	retired := s.serve(t, nil, "/-/u?status=retired").Body.String()
	if !strings.Contains(retired, `href="/-/u/bob"`) || strings.Contains(retired, `href="/-/u/alice"`) {
		t.Fatalf("the retired filter returned the wrong accounts:\n%s", retired)
	}
}

// Empty directory states distinguish an instance with no accounts, an instance
// whose accounts are all retired, and a search that only a hidden retired
// account would have matched.
func TestDirectoryHiddenRetiredEmptyStatesAndSearch(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	if _, err := s.ident.Retire("bob", "alice"); err != nil {
		t.Fatal(err)
	}

	search := s.serve(t, nil, "/-/u?q=bob").Body.String()
	for _, want := range []string{
		"No one matches this view.",
		"No active account name contains “bob”.",
		"Retired accounts are hidden by default.",
		`href="/-/u?q=bob&amp;status=all"`,
	} {
		if !strings.Contains(search, want) {
			t.Fatalf("retired-only search is missing %q:\n%s", want, search)
		}
	}

	noMatch := s.serve(t, nil, "/-/u?q=nobody").Body.String()
	if strings.Contains(noMatch, "Show all accounts") {
		t.Fatalf("a search matching no retired account showed the retired hint:\n%s", noMatch)
	}

	for _, name := range []string{"alice", "adam"} {
		if _, err := s.ident.Retire(name, "operator"); err != nil {
			t.Fatal(err)
		}
	}
	empty := s.serve(t, nil, "/-/u").Body.String()
	for _, want := range []string{
		"No active accounts.",
		"Retired accounts are hidden by default.",
		`href="/-/u?status=all"`,
	} {
		if !strings.Contains(empty, want) {
			t.Fatalf("all-retired directory is missing %q:\n%s", want, empty)
		}
	}
}

// The header is the control: each column links to itself in the other direction,
// and the current one is marked for a screen reader.
func TestDirectorySortsByItsHeaders(t *testing.T) {
	t.Parallel()
	s := newSite(t)

	// Default is the name, A to Z. alice opened the fixture's issues; adam and bob
	// have none, so a count order is a different question.
	body := s.serve(t, nil, "/-/u").Body.String()
	adam := strings.Index(body, `href="/-/u/adam"`)
	alice := strings.Index(body, `href="/-/u/alice"`)
	bob := strings.Index(body, `href="/-/u/bob"`)
	if adam < 0 || alice < 0 || bob < 0 || (adam >= alice || alice >= bob) {
		t.Fatalf("the default order is not A to Z: adam=%d alice=%d bob=%d", adam, alice, bob)
	}
	if !strings.Contains(body, `aria-sort="ascending"`) {
		t.Fatalf("the active column is not marked:\n%s", body)
	}
	// A count column starts with the largest first when it is first chosen.
	if !strings.Contains(body, "sort=issues") || !strings.Contains(body, "dir=desc") {
		t.Fatalf("the Issues header does not ask for the largest first:\n%s", body)
	}

	ordered := s.serve(t, nil, "/-/u?sort=issues&dir=desc").Body.String()
	if strings.Index(ordered, `href="/-/u/alice"`) > strings.Index(ordered, `href="/-/u/adam"`) {
		t.Fatalf("the issues order does not put the only author first:\n%s", ordered)
	}
	if !strings.Contains(ordered, `aria-sort="descending"`) {
		t.Fatalf("the issues order is not marked:\n%s", ordered)
	}
	// Clicking the same header again flips it.
	if !strings.Contains(ordered, "dir=asc") {
		t.Fatalf("the active header does not flip the direction:\n%s", ordered)
	}
	// A search keeps the order it was made in.
	if !strings.Contains(ordered, `name="sort" value="issues"`) ||
		!strings.Contains(ordered, `name="dir" value="desc"`) {
		t.Fatalf("the search form drops the order:\n%s", ordered)
	}
}

func TestParsePeopleSort(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in, dir string
		key     string
		desc    bool
	}{
		{"", "", sortName, false},
		{"name", "desc", sortName, true},
		{"issues", "desc", sortIssues, true},
		{"issues", "asc", sortIssues, false},
		// A count starts with the largest first when no direction is given.
		{"reviews", "", sortReviews, true},
		{"joined", "", sortJoined, true},
		// An unknown key or direction is the default rather than an error.
		{"bogus", "sideways", sortName, false},
	}
	for _, c := range cases {
		got := parsePeopleSort(c.in, c.dir)
		if got.key != c.key || got.desc != c.desc {
			t.Errorf("parsePeopleSort(%q, %q) = %+v", c.in, c.dir, got)
		}
	}
}

func TestSortPeopleFallsBackToTheName(t *testing.T) {
	t.Parallel()
	rows := []peopleRow{
		{Name: "carol", Summary: index.ActorSummary{Issues: 2}},
		{Name: "alice", Summary: index.ActorSummary{Issues: 2}},
		{Name: "bob", Summary: index.ActorSummary{Issues: 1}},
	}
	sortPeople(rows, peopleSort{key: sortIssues, desc: true})
	if rows[0].Name != "alice" || rows[1].Name != "carol" || rows[2].Name != "bob" {
		t.Fatalf("sorted rows = %v", rows)
	}
	sortPeople(rows, peopleSort{key: sortName})
	if rows[0].Name != "alice" || rows[1].Name != "bob" || rows[2].Name != "carol" {
		t.Fatalf("name order = %v", rows)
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
	if got := profileURL("alice", "")(1); got != "/-/u/alice" {
		t.Fatalf("first page = %q", got)
	}
	// A filtered page keeps the filter the reader chose, in the page's spelling.
	if got := profileURL("alice", "reviews")(2); got != "/-/u/alice?page=2&type=reviews" {
		t.Fatalf("filtered page = %q", got)
	}
	// The default directory URL stays short.
	if got := peopleURL("", "", peopleSort{key: sortName}, 1); got != "/-/u" {
		t.Fatalf("directory first page = %q", got)
	}
	if got := peopleURL("ali", "", peopleSort{key: sortName}, 2); got != "/-/u?page=2&q=ali" {
		t.Fatalf("searched page = %q", got)
	}
	// The search, the status and the order all survive a page link.
	if got := peopleURL("a", "active", peopleSort{key: sortReviews, desc: true}, 2); got != "/-/u?dir=desc&page=2&q=a&sort=reviews&status=active" {
		t.Fatalf("filtered and sorted page = %q", got)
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
	if !known.Known || known.Href != "/-/u/alice" || known.Name != "alice" {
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

// A directory of a large project pages server-side, and the page link keeps the
// question the reader asked: the order, the status and the search.
func TestDirectoryPaginates(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for i := 0; i < peoplePage+5; i++ {
		if _, _, err := s.ident.CreateWithInvite(fmt.Sprintf("user-%03d", i), "setup", time.Hour); err != nil {
			t.Fatal(err)
		}
	}

	first := s.serve(t, nil, "/-/u").Body.String()
	if got := strings.Count(first, `class="people-name"`); got != peoplePage {
		t.Fatalf("first page shows %d rows, want %d", got, peoplePage)
	}
	if !strings.Contains(first, `href="/-/u?page=2"`) {
		t.Fatalf("the first page has no link to the second:\n%s", first)
	}

	second := s.serve(t, nil, "/-/u?sort=joined&dir=desc&page=2").Body.String()
	want := 3 + peoplePage + 5 - peoplePage // the fixture's accounts plus the extra ones
	if got := strings.Count(second, `class="people-name"`); got != want {
		t.Fatalf("second page shows %d rows, want %d", got, want)
	}
	if !strings.Contains(second, "sort=joined") || !strings.Contains(second, "dir=desc") {
		t.Fatalf("a page link drops the order:\n%s", second)
	}
}
