package server_test

// The landing page is the instance's front door: identity, repositories, and a short
// activity rail. The full feed has its own page so the landing page can stay
// about the work rather than the log.

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

func TestHomeIsALandingPage(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) {
		c.InstanceName = "Acme Forge"
	})
	f.publish(f.repo)
	f.instanceRepo(t, map[string][]byte{"profile/README.md": []byte("What this forge is for.")})

	code, body := f.get("/")
	if code != 200 {
		t.Fatalf("home = %d", code)
	}
	for _, want := range []string{
		`class="hero"`, "<h1>Home</h1>",
		`readme-card`, `class="md readme-body"`, "What this forge is for.",
		`class="repo-card home-repo-card"`, `href="/demo"`, `href="/demo/tree/main"`,
		"No commits yet", "Open repository",
		"Latest", `href="/-/activity"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("home is missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{
		`class="readme-head"`, `class="readme-name"`,
		`href="/?edit=1`, `name="intro"`,
	} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("home still has the old introduction header or editor %q:\n%s", unwanted, body)
		}
	}
	if strings.Contains(body, "Recent activity") {
		t.Fatalf("home still leads with the feed:\n%s", body)
	}
	if strings.Contains(body, `<h2>Home</h2>`) {
		t.Fatalf("home repeats the page heading as a section heading:\n%s", body)
	}
	// The introduction belongs to the repository column, not the whole page.
	main := strings.Index(body, `class="home-main"`)
	readme := strings.Index(body, "readme-card")
	rail := strings.Index(body, `class="home-rail"`)
	if main < 0 || readme < 0 || rail < 0 || main > readme || readme > rail {
		t.Fatalf("the introduction is not inside the repository column (main=%d readme=%d rail=%d):\n%s", main, readme, rail, body)
	}
}

func TestHomeHeadingIsHome(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, body := f.get("/")
	if !strings.Contains(body, "<h1>Home</h1>") {
		t.Fatalf("home is missing the Home heading:\n%s", body)
	}
	if !strings.Contains(body, "<title>Home ·") {
		t.Fatalf("home document title does not match its heading:\n%s", body)
	}
	if strings.Contains(body, "<h1>Vole</h1>") {
		t.Fatalf("home repeats the instance name as its heading:\n%s", body)
	}
}

func TestHomePutsNewRepositoryInTheHero(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.publish(f.repo)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	_, body := f.browserGet(t, "/", cookie)

	hero := strings.Index(body, `class="hero"`)
	button := strings.Index(body, `href="/-/repos/new"`)
	grid := strings.Index(body, `class="home-grid"`)
	if hero < 0 || button < 0 || grid < 0 || hero > button || button > grid {
		t.Fatalf("the New repository action is not in the page header (hero=%d button=%d grid=%d):\n%s", hero, button, grid, body)
	}
}

func TestHomeHasTheCleanTopBar(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	_, body := f.get("/")
	for _, want := range []string{
		`class="topbar"`, `class="topnav"`, `href="/-/activity"`, `>Home</a>`,
		`class="topsearch"`, `class="topsearch-box"`, `href="/-/login"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("home is missing the top-bar marker %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{`class="rail"`, `src="/-/static/nav.js"`, `>Projects</a>`, `>Repositories</a>`, `href="/-/runners"`, `href="/-/admin"`} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("home still has %q:\n%s", unwanted, body)
		}
	}

	_, cookie := f.browserSession(t, f.ownerID)
	_, body = f.browserGet(t, "/", cookie)
	for _, want := range []string{`class="account-menu"`, `class="account-pop"`, `href="/-/account"`, `action="/-/logout"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("signed-in top bar is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `href="/-/admin"`) {
		t.Fatalf("non-admin sees the Status link:\n%s", body)
	}

	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, body = f.browserGet(t, "/", cookie)
	if !strings.Contains(body, `href="/-/admin"`) {
		t.Fatalf("instance admin does not see the Status link:\n%s", body)
	}
}

func TestHomeSearchShowsProjectCards(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	_, body := f.get("/?q=demo")
	for _, want := range []string{"Results", `class="repo-card home-repo-card"`, `href="/demo"`, "clear search"} {
		if !strings.Contains(body, want) {
			t.Fatalf("search results are missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `class="home-rail"`) {
		t.Fatalf("search results kept the landing-page activity rail:\n%s", body)
	}

	_, body = f.get("/?q=nomatch")
	if !strings.Contains(body, "No repositories match") {
		t.Fatalf("empty search state missing:\n%s", body)
	}
}

func TestInstanceActivityListsOnlyVisibleRepositories(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	// The public repository has a commit (not an event), an issue, and a release.
	work := workRepo(t, map[string]string{"readme.md": "public\n"})
	if _, errs, err := runGit(t, work, "commit", "--allow-empty", "-qm", "public-commit"); err != nil {
		t.Fatalf("public commit: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "public release"); err != nil {
		t.Fatalf("public tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main", "refs/tags/v1.0.0"); err != nil {
		t.Fatalf("public push: %s", errs)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("public clone: %s", errs)
	}
	if _, errs, err := f.cli(clone, "issue", "new", "--title", "public-issue-marker", "-m", "body"); err != nil {
		t.Fatalf("public issue: %v\n%s", err, errs)
	}

	secret, err := f.srv.Repos.Create("secret", repo.CreateOptions{Owner: f.ownerID, Description: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secret); err != nil {
		t.Fatal(err)
	}
	privateWork := workRepo(t, map[string]string{"hidden.md": "private\n"})
	if _, errs, err := runGit(t, privateWork, "commit", "--allow-empty", "-qm", "private-commit"); err != nil {
		t.Fatalf("private commit: %s", errs)
	}
	if _, errs, err := f.git(privateWork, "push", f.sshURL("secret"), "main:refs/heads/main"); err != nil {
		t.Fatalf("private push: %s", errs)
	}
	privateClone := filepath.Join(t.TempDir(), "private-clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL("secret"), privateClone); err != nil {
		t.Fatalf("private clone: %s", errs)
	}
	if _, errs, err := f.cli(privateClone, "issue", "new", "--title", "private-issue-marker", "-m", "body"); err != nil {
		t.Fatalf("private issue: %v\n%s", err, errs)
	}

	code, body := f.get("/-/activity")
	if code != 200 {
		t.Fatalf("activity = %d", code)
	}
	for _, want := range []string{`href="/demo"`, "public-issue-marker", "v1.0.0", "released"} {
		if !strings.Contains(body, want) {
			t.Fatalf("activity feed is missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"private-issue-marker", `href="/secret"`, "public-commit", "private-commit", "committed"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("activity feed contains %q:\n%s", unwanted, body)
		}
	}

	_, body = f.get("/-/activity?kind=issues")
	if !strings.Contains(body, "public-issue-marker") || strings.Contains(body, "v1.0.0") {
		t.Fatalf("issue filter is wrong:\n%s", body)
	}
	_, body = f.get("/-/activity?kind=releases")
	if !strings.Contains(body, "v1.0.0") || strings.Contains(body, "public-issue-marker") {
		t.Fatalf("release filter is wrong:\n%s", body)
	}
}

func TestFirstRunOnboardingIsAnInstanceAdminPage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	// The fixture's one repository is owned by the account we sign in as, so
	// remove it to reach the state a fresh instance is in: an admin and no
	// repositories.
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Repos.Delete(f.repo, f.ownerID); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Remove(m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("home = %d", resp.StatusCode)
	}
	for _, want := range []string{"No repositories yet", "New repository", "Or from the instance directory", "vole admin repo create demo", `href="/-/repos/new"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("first-run page is missing %q:\n%s", want, body)
		}
	}
}

func TestHomeCardShowsTopLanguage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"main.go": "package main\n", "README.md": "readme\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	_, body := f.get("/")
	if !strings.Contains(body, `class="lang-dot lang-go"`) || !strings.Contains(body, `class="repo-lang"`) {
		t.Fatalf("home card has no top-language marker:\n%s", body)
	}
}

func TestHomeCardShowsLatestCommitAndDefaultBranch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"main.go": "package main\n"})
	if _, errs, err := runGit(t, work, "commit", "--allow-empty", "-qm", "Show the forge on the home card"); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	_, body := f.get("/")
	for _, want := range []string{
		`class="repo-card home-repo-card"`, `class="repo-commit"`,
		"Show the forge on the home card", `href="/demo/commit/`,
		`class="repo-commit-meta"`, `class="chip repo-branch"`, `href="/demo/tree/main"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("home card is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "No commits yet") {
		t.Fatalf("home card shows the empty state after a push:\n%s", body)
	}
}

// TestHomeRailShowsTheNewestEventsAcrossRepositories pins the rail to the events
// table: the newest events, bounded to what fits, with no per-repository walk of
// the whole feed.
func TestHomeRailShowsTheNewestEventsAcrossRepositories(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	f.instanceRepo(t, map[string][]byte{"profile/README.md": []byte("What this forge is for.")})
	m := mustRepo(t, f)
	base := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 12; i++ {
		iss, err := metadata.NewIssue(fmt.Sprintf("rail %02d", i), "body\n", "keenan", nil, nil, base.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.CreateIssue(m.Git(), iss, "keenan"); err != nil {
			t.Fatal(err)
		}
	}
	_, body := f.get("/")
	if n := strings.Count(body, `class="activity-event"`); n != 10 {
		t.Fatalf("the rail shows %d events, want %d", n, 10)
	}
	if !strings.Contains(body, "rail 11") || strings.Contains(body, "rail 00") {
		t.Fatalf("the rail is not the newest events:\n%s", body)
	}
}
