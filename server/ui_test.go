package server_test

// The shell is shared by every page: a missing path, a private repository, and a
// normal page must all come back as Vole HTML, not as a bare Go error string.

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/config"
)

func TestUnknownPathIsAVolePage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.get("/no/such/page")
	if code != 404 {
		t.Fatalf("unknown path = %d, want 404", code)
	}
	if !strings.Contains(body, "Back to repositories") {
		t.Fatalf("unknown path is not the styled not-found page:\n%s", body)
	}
}

// The instance name is the product an organisation runs: it belongs in the one
// place a reader always looks, the tab, and in the brand link's accessible name.
func TestInstanceNameReachesThePageChrome(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.InstanceName = "Acme Forge" })
	f.publish(f.repo)
	for _, path := range []string{"/", "/" + f.repo, "/" + f.repo + "/issues", "/no/such/page"} {
		code, body := f.get(path)
		if code != 200 && code != 404 {
			t.Fatalf("%s = %d", path, code)
		}
		if !strings.Contains(body, " · Acme Forge</title>") {
			t.Fatalf("%s does not name the instance in its tab title:\n%s", path, body)
		}
		if !strings.Contains(body, `aria-label="Acme Forge home"`) {
			t.Fatalf("%s does not name the instance in the brand link:\n%s", path, body)
		}
		if strings.Contains(body, "· Vole</title>") || strings.Contains(body, `aria-label="Vole home"`) {
			t.Fatalf("%s still calls the instance Vole:\n%s", path, body)
		}
	}
}

// An instance that never set a name is Vole, and the shell must not render the
// separator on its own when a page has no title to put in front of it.
func TestChromeDoesNotDangleASeparatorWithoutAName(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, path := range []string{"/", "/no/such/page"} {
		_, body := f.get(path)
		if !strings.Contains(body, "· Vole</title>") {
			t.Fatalf("%s does not fall back to Vole in the tab title:\n%s", path, body)
		}
		if strings.Contains(body, "<title>· ") || strings.Contains(body, `aria-label=" home"`) {
			t.Fatalf("%s renders a dangling separator or an empty label:\n%s", path, body)
		}
	}
}

func TestRepositoryPagesShareTheTabHeader(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	for _, path := range []string{
		"/" + f.repo,
		"/" + f.repo + "/activity",
		"/" + f.repo + "/source",
		"/" + f.repo + "/issues",
		"/" + f.repo + "/changes",
		"/" + f.repo + "/releases",
		"/" + f.repo + "/runs",
		"/" + f.repo + "/locks",
	} {
		code, body := f.get(path)
		if code != 200 {
			t.Fatalf("%s = %d", path, code)
		}
		for _, want := range []string{`class="repotab`, ">Activity<", ">Source<", ">Issues <span class=\"chip-count\" id=\"repo-issue-count\">0</span><", ">Changes <span class=\"chip-count\" id=\"repo-request-count\">0</span><", ">Releases<", ">Runs<", ">Locks<"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s is missing the %s tab:\n%s", path, want, body)
			}
		}
		if !strings.Contains(body, `class="page-sub"`) {
			t.Fatalf("%s is missing its page subtitle:\n%s", path, body)
		}
		if !strings.Contains(body, `class="page-head"`) {
			t.Fatalf("%s is missing the shared page header:\n%s", path, body)
		}
	}
}

func TestRepoTabsCountOpenIssuesAndRequests(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	// Two issues, one closed: the badge counts what the Issues tab lists by
	// default, not every record on the metadata branch.
	work := f.issuesRepo(t, map[string]string{
		"issues/01M5JR2JK29KKMAA1T9MDNTQ01/issue.md": issueFile(
			"Still open", "keenan", "open", "2026-10-22T21:00:00Z", nil, ""),
		"issues/01M5JR2JK29KKMAA1T9MDNTQ02/issue.md": issueFile(
			"Already closed", "keenan", "closed", "2026-10-22T21:00:00Z", nil, ""),
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push issues: %v\n%s", err, errs)
	}

	// The request only has to exist and be open for the header to count it; the
	// tab count does not read the branch or the diff.
	head := strings.Repeat("a", 40)
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/01M5JR2JK29KKMAA1T9MDNTR01/change.md": requestFileTitled(
			"Still open", "main", head, "keenan", "open\n"),
		"changes/01M5JR2JK29KKMAA1T9MDNTR02/change.md": requestFileState(
			"Already closed", "main", head, "keenan", "closed", "closed\n"),
	}, "requests"); err != nil {
		t.Fatalf("requests push: %v", err)
	}

	// The header is shared, so a page that shows nothing but code must carry the
	// same counts as the lists themselves.
	code, body := f.get("/" + f.repo + "/source")
	if code != 200 {
		t.Fatalf("code page = %d", code)
	}
	for _, want := range []string{
		`>Issues <span class="chip-count" id="repo-issue-count">1</span>`,
		`>Changes <span class="chip-count" id="repo-request-count">1</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the repository tabs do not show %q:\n%s", want, body)
		}
	}
}

func TestRepoTabShowsNameAndVisibility(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	// A new repository is private until its ACL default is raised to read.
	_, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/"+f.repo, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `class="repotab active"`) ||
		!strings.Contains(body, `title="Private repository"`) || !strings.Contains(body, "demo</div>") {
		t.Fatalf("private repo header = %d:\n%s", resp.StatusCode, body)
	}
	if strings.Index(body, `class="repo-name"`) > strings.Index(body, `class="tabs"`) {
		t.Fatalf("repository title is not above the tabs:\n%s", body)
	}

	f.publish(f.repo)
	_, body = f.get("/" + f.repo + "/source")
	if !strings.Contains(body, `title="Public repository"`) || !strings.Contains(body, ">Overview</a>") {
		t.Fatalf("public repo header does not show the globe state or Overview tab:\n%s", body)
	}
}

func TestStaticAssetsAreServedFromTheBinary(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.get("/-/static/vole.css")
	if code != 200 {
		t.Fatalf("stylesheet = %d", code)
	}
	if !strings.Contains(body, "--accent") {
		t.Fatalf("stylesheet does not look like the token sheet:\n%s", body[:min(len(body), 200)])
	}
}

// Everforest and the other built-in palettes are scoped to the attribute
// theme.js sets. The shell starts on Everforest dark/medium, the account page
// owns the picker, and every variant is scoped to the attribute theme.js sets.
// If the shell stops naming a sheet the picker does nothing. The instance
// repository may add its own themes; instance_repo_test.go covers that path.
func TestEverforestThemesAndAccountPicker(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	code, shell := f.get("/")
	if code != 200 {
		t.Fatalf("landing page = %d", code)
	}
	for _, want := range []string{
		`src="/-/static/theme.js"`,
		`href="/-/static/everforest.css"`,
		`href="/-/static/palettes.css"`,
		`data-theme="everforest-dark-medium"`,
		`data-font-scale="medium"`,
	} {
		if !strings.Contains(shell, want) {
			t.Errorf("the shell does not carry %s", want)
		}
	}
	if strings.Contains(shell, "data-theme-select") {
		t.Error("the theme picker belongs on the account page, not in the global bar")
	}
	if script, sheet := strings.Index(shell, "/-/static/theme.js"), strings.Index(shell, "/-/static/vole.css"); script < 0 || sheet < 0 || script > sheet {
		t.Error("theme.js must run before the stylesheet so a stored choice does not flash")
	}

	_, cookie := f.browserSession(t, f.ownerID)
	resp, account := f.browserGet(t, "/-/account", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("/-/account = %d", resp.StatusCode)
	}
	if !strings.Contains(account, "data-theme-select") || !strings.Contains(account, `value="system"`) {
		t.Fatal("the account page does not carry the theme picker")
	}
	if !strings.Contains(account, "data-font-scale-select") {
		t.Fatal("the account page does not carry the text-size picker")
	}
	for _, size := range []string{"small", "medium", "large"} {
		if !strings.Contains(account, `value="`+size+`"`) {
			t.Errorf("the text-size picker does not offer %s", size)
		}
	}
	for _, variant := range []string{
		"everforest-dark-hard",
		"everforest-dark-medium",
		"everforest-dark-soft",
		"everforest-light-hard",
		"everforest-light-medium",
		"everforest-light-soft",
		"catppuccin-mocha",
		"catppuccin-latte",
		"nord",
		"solarized-light",
		"rose-pine-moon",
		"rose-pine-dawn",
		"kanagawa-wave",
		"dracula",
		"tokyo-night",
		"ayu-light",
	} {
		if !strings.Contains(account, `value="`+variant+`"`) {
			t.Errorf("the theme picker does not offer %s", variant)
		}
	}

	code, css := f.get("/-/static/everforest.css")
	if code != 200 {
		t.Fatalf("/-/static/everforest.css = %d", code)
	}
	for _, variant := range []string{
		"everforest-dark-hard",
		"everforest-dark-medium",
		"everforest-dark-soft",
		"everforest-light-hard",
		"everforest-light-medium",
		"everforest-light-soft",
	} {
		if !strings.Contains(css, `data-theme="`+variant+`"`) {
			t.Errorf("the Everforest sheet does not define %s", variant)
		}
	}
	if !strings.Contains(css, `--ef-green: #a7c080`) {
		t.Fatal("the Everforest sheet does not carry the dark palette")
	}
	if strings.Contains(css, "\nbody {") {
		t.Fatal("the Everforest sheet has an unscoped body rule and would restyle the fallback")
	}

	code, palettes := f.get("/-/static/palettes.css")
	if code != 200 {
		t.Fatalf("/-/static/palettes.css = %d", code)
	}
	for _, variant := range []string{
		"catppuccin-mocha",
		"catppuccin-latte",
		"nord",
		"solarized-light",
		"rose-pine-moon",
		"rose-pine-dawn",
		"kanagawa-wave",
		"dracula",
		"tokyo-night",
		"ayu-light",
	} {
		if !strings.Contains(palettes, `data-theme="`+variant+`"`) {
			t.Errorf("the palette sheet does not define %s", variant)
		}
	}
	if strings.Contains(palettes, "\nbody {") {
		t.Fatal("the palette sheet has an unscoped body rule and would restyle the fallback")
	}

	code, base := f.get("/-/static/vole.css")
	if code != 200 {
		t.Fatalf("/-/static/vole.css = %d", code)
	}
	for _, want := range []string{`--font-scale: 0.9`, `--font-scale: 1.1`, `--text-md: 13.2px`, `font-size: calc(var(--text-md) * var(--font-scale))`} {
		if !strings.Contains(base, want) {
			t.Errorf("the base sheet does not carry the text-size scaling %s", want)
		}
	}

	code, script := f.get("/-/static/theme.js")
	if code != 200 {
		t.Fatalf("/-/static/theme.js = %d", code)
	}
	for _, want := range []string{"localStorage", "dataset.theme", "dataset.themes", "prefers-color-scheme", "everforest-light-medium", "dataset.fontScale", "vole-font-scale"} {
		if !strings.Contains(script, want) {
			t.Errorf("the theme script does not carry %s", want)
		}
	}
}

// The account page used to render its tables bare, so they had no border or
// rounded corners. Every data table on a page surface belongs in a panel.
func TestAccountTablesUseThePanelSurface(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/-/account", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("/-/account = %d", resp.StatusCode)
	}
	for _, heading := range []string{"SSH keys", "Sessions"} {
		at := strings.Index(body, "<h2>"+heading+"</h2>")
		if at < 0 {
			t.Fatalf("account page has no %s section", heading)
		}
		section := body[at:]
		panel, table := strings.Index(section, `<div class="panel">`), strings.Index(section, "<table")
		if panel < 0 || table < 0 || panel > table {
			t.Errorf("%s table is not inside a panel", heading)
		}
	}
}

// Prism uses "comment" for a syntax token, so an unscoped .comment rule paints
// the discussion card's background and border behind every comment-coloured line
// in a blob or diff. The card is always an <article>, and its base rule names it.
func TestCommentCardStyleDoesNotMatchPrismTokens(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, css := f.get("/-/static/vole.css")
	if code != 200 {
		t.Fatalf("stylesheet = %d", code)
	}
	if !strings.Contains(css, "article.comment {") {
		t.Fatal("the comment card's base rule is not scoped to article.comment")
	}
	if strings.Contains(css, "\n.comment {") {
		t.Fatal("an unscoped .comment rule also matches Prism's comment token")
	}
}

// Sign-in, registration and enrollment are one card on an otherwise empty
// page. The card was capped at a readable measure but pinned to the page's left
// edge, so a wide window left it far off the center line the topbar and every
// other page share. The rule must keep its measure and center its column; the
// vertical offset is a judgement call and may be retuned.
func TestAuthPagesCenterTheirColumn(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) {
		c.PublicURL = "https://forge.test"
		c.OpenRegistration = true
	})

	for _, path := range []string{"/-/login", "/-/register", "/-/invite"} {
		resp, body := f.browserGet(t, path, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d", path, resp.StatusCode)
		}
		if !strings.Contains(body, `class="auth"`) {
			t.Errorf("%s does not render its card in the auth column", path)
		}
	}

	code, css := f.get("/-/static/vole.css")
	if code != http.StatusOK {
		t.Fatalf("stylesheet = %d", code)
	}
	at := strings.Index(css, "\n.auth {")
	if at < 0 {
		t.Fatal("the stylesheet has no .auth rule")
	}
	rule := css[at+1:]
	rule = rule[:strings.Index(rule, "}")+1]
	if !strings.Contains(rule, "max-width: 34rem") {
		t.Errorf(".auth lost its readable measure: %s", rule)
	}
	// Centering may be spelled margin-inline: auto or as a shorthand; what it
	// must not do is drop the auto margin, which pins the column left again.
	if !strings.Contains(rule, "auto") {
		t.Errorf(".auth does not center its column: %s", rule)
	}
}

// HTMX adds its indicator styles with a <style> element unless told not to.
// style-src 'self' blocks that injection, so the shell must carry the config
// that turns it off and the stylesheet must carry the rules it would have added.
func TestHTMXDoesNotInjectInlineStyles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, shell := f.get("/")
	if code != 200 {
		t.Fatalf("landing page = %d", code)
	}
	if !strings.Contains(shell, `name="htmx-config"`) ||
		!strings.Contains(shell, `"includeIndicatorStyles":false`) ||
		!strings.Contains(shell, `"allowEval":false`) {
		t.Fatal("the shell does not turn off HTMX's inline indicator styles or eval")
	}
	code, css := f.get("/-/static/vole.css")
	if code != 200 {
		t.Fatalf("stylesheet = %d", code)
	}
	if !strings.Contains(css, ".htmx-indicator") || !strings.Contains(css, ".htmx-request .htmx-indicator") {
		t.Fatal("the stylesheet does not carry HTMX's indicator rules")
	}
}

// TestTheEmblemShipsAndTheShellNamesIt: the header mask and the favicon are
// separate assets now, so a page that points at a name nobody ships is still a
// broken mark or tab icon. This is the test that would have caught the rename.
func TestTheEmblemShipsAndTheShellNamesIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	for _, name := range []string{"logo.png", "vole-head.png", "vole-head-solid.png", "favicon-32.png", "favicon-32-dark.png", "favicon-16.png", "favicon-16-dark.png"} {
		resp, err := http.Get(f.http.URL + "/-/static/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			t.Fatalf("/-/static/%s = %d", name, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "png") {
			resp.Body.Close()
			t.Fatalf("%s Content-Type = %q", name, ct)
		}
		head := make([]byte, 8)
		if _, err := io.ReadFull(resp.Body, head); err != nil {
			resp.Body.Close()
			t.Fatal(err)
		}
		resp.Body.Close()
		if string(head) != "\x89PNG\r\n\x1a\n" {
			t.Errorf("%s is not a PNG: %x", name, head)
		}
	}

	code, shell := f.get("/")
	if code != http.StatusOK {
		t.Fatalf("landing page = %d", code)
	}
	if !strings.Contains(shell, `href="/-/static/favicon-32.png"`) ||
		!strings.Contains(shell, `href="/-/static/favicon-32-dark.png"`) ||
		!strings.Contains(shell, `href="/-/static/favicon.svg"`) ||
		!strings.Contains(shell, `media="(prefers-color-scheme: dark)"`) {
		t.Error("the shell does not name the light/dark fallback and SVG favicons")
	}
	if !strings.Contains(shell, `<span class="mark"`) {
		t.Error("the header does not use the head mark")
	}
	code, css := f.get("/-/static/vole.css")
	if code != http.StatusOK {
		t.Fatalf("stylesheet = %d", code)
	}
	if !strings.Contains(css, `url("/-/static/vole-head.png")`) ||
		!strings.Contains(css, `url("/-/static/vole-head-solid.png")`) ||
		!strings.Contains(css, "--mark-fill: currentColor") ||
		!strings.Contains(css, "--mark-outline: transparent") ||
		!strings.Contains(css, "--mark-fill: var(--bg)") ||
		!strings.Contains(css, "--mark-outline: var(--fg)") {
		t.Error("the head mark does not carry the emblem and light-outline treatment")
	}

	code, svg := f.get("/-/static/favicon.svg")
	if code != http.StatusOK || !strings.Contains(svg, "<svg") {
		t.Fatalf("/-/static/favicon.svg = %d and does not look like an SVG", code)
	}
	if !strings.Contains(svg, "prefers-color-scheme") || !strings.Contains(svg, "#000") || !strings.Contains(svg, "#fff") {
		t.Error("the SVG favicon does not switch between black and white with the browser preference")
	}
	if _, script := f.get("/-/static/theme.js"); strings.Contains(script, "favicon") {
		t.Error("the app theme must not choose the favicon; the browser window preference does")
	}
	if strings.Contains(shell, "logo.svg") {
		t.Error("the shell still points at the removed logo.svg")
	}
}

// Lexend and JetBrains Mono are embedded, not fetched from a CDN. The WOFF2
// magic and the OFL files beside them are the two things a deployer cannot
// discover from the page shell alone.
func TestSelfHostedFontsAreEmbedded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	for _, name := range []string{
		"lexend-latin.woff2",
		"lexend-latin-ext.woff2",
		"jetbrains-mono-latin.woff2",
		"jetbrains-mono-latin-ext.woff2",
		"jetbrains-mono-italic-latin.woff2",
		"jetbrains-mono-italic-latin-ext.woff2",
	} {
		resp, err := http.Get(f.http.URL + "/-/static/fonts/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			t.Fatalf("/-/static/fonts/%s = %d", name, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "font/woff2") {
			resp.Body.Close()
			t.Fatalf("%s Content-Type = %q", name, ct)
		}
		head := make([]byte, 4)
		if _, err := io.ReadFull(resp.Body, head); err != nil {
			resp.Body.Close()
			t.Fatal(err)
		}
		resp.Body.Close()
		if string(head) != "wOF2" {
			t.Errorf("%s is not a WOFF2 file: %x", name, head)
		}
	}

	code, css := f.get("/-/static/vole.css")
	if code != http.StatusOK {
		t.Fatalf("/-/static/vole.css = %d", code)
	}
	for _, want := range []string{
		`@font-face`,
		`font-family: "Lexend"`,
		`font-family: "JetBrains Mono"`,
		`/-/static/fonts/lexend-latin.woff2`,
		`/-/static/fonts/jetbrains-mono-latin.woff2`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("the stylesheet does not carry %s", want)
		}
	}
	for _, name := range []string{"OFL-Lexend.txt", "OFL-JetBrainsMono.txt"} {
		code, body := f.get("/-/static/fonts/" + name)
		if code != http.StatusOK || !strings.Contains(body, "SIL OPEN FONT LICENSE") {
			t.Errorf("/-/static/fonts/%s is missing or does not look like the OFL text", name)
		}
	}
}

func TestRunsPageListsQueuedWork(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	run := queuedRun("01RUNPAGETEST0000000000000", f.repo, "unit-tests", time.Now().UTC())
	if _, err := f.srv.Runs.Enqueue(run, nil); err != nil {
		t.Fatal(err)
	}
	code, body := f.get("/" + f.repo + "/runs")
	if code != 200 {
		t.Fatalf("runs page = %d", code)
	}
	for _, want := range []string{
		"unit-tests", "/" + f.repo + "/runs/" + run.ID,
		"Workflow runs for this repository",
		`All <span class="chip-count">1</span>`,
		`Queued <span class="chip-count">1</span>`,
		`Canceled <span class="chip-count">0</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("runs page does not show %q:\n%s", want, body)
		}
	}
}

func TestOverviewAndActivityPages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"README.md": "# Overview project\n\nA short description.\n",
		"main.go":   "package main\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	code, body := f.get("/" + f.repo)
	if code != 200 {
		t.Fatalf("overview = %d", code)
	}
	for _, want := range []string{"Overview project", "Recent commits", "Recent issues", "Recent changes", "No open issues.", "No open changes.", "Recent runs", "contributors", "Languages", "Go"} {
		if !strings.Contains(body, want) {
			t.Fatalf("overview page does not show %q:\n%s", want, body)
		}
	}
	// The activity tab is a separate page. Commits are not feed events: they
	// belong to the overview and the code browser.
	code, body = f.get("/" + f.repo + "/activity")
	if code != 200 || !strings.Contains(body, "Activity") || strings.Contains(body, "committed") {
		t.Fatalf("activity page = %d:\n%s", code, body)
	}
	// Code browsing moved to its own tab, and that page still lists the tree.
	if code, codePage := f.get("/" + f.repo + "/source"); code != 200 || !strings.Contains(codePage, "main.go") {
		t.Fatalf("code page = %d:\n%s", code, codePage)
	}
}

func TestOverviewShowsRecentOpenIssuesAndChanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"README.md": "# Overview project\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	const (
		openIssueID   = "01M5JR2JK29KKMAA1T9MDNTP01"
		closedIssueID = "01M5JR2JK29KKMAA1T9MDNTP02"
	)
	issues := f.issuesRepo(t, map[string]string{
		"issues/" + openIssueID + "/issue.md": issueFile(
			"Overview open issue", "keenan", "open", "2026-10-22T21:00:00Z", nil, ""),
		"issues/" + closedIssueID + "/issue.md": issueFile(
			"Overview closed issue", "keenan", "closed", "2026-10-23T21:00:00Z", nil, ""),
	})
	if _, errs, err := f.git(issues, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push issues: %v\n%s", err, errs)
	}

	const (
		openChangeID   = "01M5JR2JK29KKMAA1T9MDNTR01"
		closedChangeID = "01M5JR2JK29KKMAA1T9MDNTR02"
	)
	head := strings.Repeat("a", 40)
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + openChangeID + "/change.md": requestFileState(
			"Overview open change", "main", head, "keenan", "open", "open\n"),
		"changes/" + closedChangeID + "/change.md": requestFileState(
			"Overview closed change", "main", head, "keenan", "closed", "closed\n"),
	}, "requests"); err != nil {
		t.Fatalf("requests push: %v", err)
	}

	code, body := f.get("/" + f.repo)
	if code != 200 {
		t.Fatalf("overview = %d", code)
	}
	for _, want := range []string{
		"Recent issues", "Recent changes",
		"Overview open issue", "Overview open change",
		`href="/` + f.repo + `/issues/` + openIssueID + `"`,
		`href="/` + f.repo + `/changes/` + openChangeID + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("overview does not show %q:\n%s", want, body)
		}
	}
	for _, gone := range []string{"Overview closed issue", "Overview closed change"} {
		if strings.Contains(body, gone) {
			t.Fatalf("overview shows closed record %q:\n%s", gone, body)
		}
	}
}

func TestOverviewContributorsAreAccountsNotCommitAuthors(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	f.addWriter(t) // wilbur

	const (
		keenanIssue = "01M5JR2JK29KKMAA1T9MDNTP11"
		wilburIssue = "01M5JR2JK29KKMAA1T9MDNTP12"
		changeID    = "01M5JR2JK29KKMAA1T9MDNTR11"
	)
	head := strings.Repeat("a", 40)
	issues := f.issuesRepo(t, map[string]string{
		"issues/" + keenanIssue + "/issue.md": issueFile(
			"Reported by keenan", "keenan", "open", "2026-10-22T21:00:00Z", nil, ""),
		"issues/" + wilburIssue + "/issue.md": issueFile(
			"Reported by wilbur", "wilbur", "open", "2026-10-22T21:01:00Z", nil, ""),
	})
	if _, errs, err := f.git(issues, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push issues: %v\n%s", err, errs)
	}

	// Wilbur's change closes both reports and carries keenan's approval of the
	// exact head that merged.
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"issues/" + keenanIssue + "/issue.md": issueFile(
			"Reported by keenan", "keenan", "closed", "2026-10-22T21:00:00Z", nil, ""),
		"issues/" + wilburIssue + "/issue.md": issueFile(
			"Reported by wilbur", "wilbur", "closed", "2026-10-22T21:01:00Z", nil, ""),
		"changes/" + changeID + "/change.md": requestFileMerged(
			"Fix both reports", "main", head, "wilbur", "keenan",
			[]string{keenanIssue, wilburIssue}),
		"changes/" + changeID + "/approvals/keenan.md": approvalFile("main", head),
	}, "merge wilbur's change"); err != nil {
		t.Fatalf("push merged change: %v", err)
	}

	code, body := f.get("/" + f.repo)
	if code != 200 {
		t.Fatalf("overview = %d", code)
	}
	for _, want := range []string{
		"Contributors",
		`href="/-/u/wilbur"`,
		`data-tip="1 change merged"`, `data-tip="2 issues fixed"`, `data-tip="1 issue reported"`,
		`href="/-/u/keenan"`, `data-tip="1 review"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("overview does not show %q:\n%s", want, body)
		}
	}
}

func TestCodeBrowserTreeAndFragments(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"README.md":       "# Code browser\n",
		"main.go":         "package main\n",
		"internal/run.go": "package internal\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	code, body := f.get("/" + f.repo + "/source")
	if code != 200 {
		t.Fatalf("code browser = %d", code)
	}
	for _, want := range []string{
		`id="file-tree"`, `id="code-main"`, `data-path="internal/run.go"`,
		`data-path="README.md"`, "tree-file active", "internal",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("code browser does not contain %q:\n%s", want, body)
		}
	}

	// A file click is a fragment: the tree stays put and the main pane is replaced.
	resp, fragment := f.htmxGet(t, "/"+f.repo+"/blob/main/internal/run.go", "")
	if resp.StatusCode != 200 || !strings.Contains(fragment, `id="code-main"`) ||
		!strings.Contains(fragment, `data-mode="blob"`) ||
		strings.Contains(fragment, "<!doctype html>") ||
		strings.Contains(fragment, `id="file-tree"`) ||
		!strings.Contains(fragment, `data-highlight="go"`) {
		t.Fatalf("blob fragment = %d:\n%s", resp.StatusCode, fragment)
	}

	// A directory click replaces the main pane with a listing whose child links
	// carry the directory path rather than only the leaf name.
	resp, fragment = f.htmxGet(t, "/"+f.repo+"/tree/main/internal", "")
	if resp.StatusCode != 200 || !strings.Contains(fragment, `data-mode="tree"`) ||
		!strings.Contains(fragment, "/"+f.repo+"/blob/main/internal/run.go") {
		t.Fatalf("tree fragment = %d:\n%s", resp.StatusCode, fragment)
	}

	// The branch crumb returns to the Code overview, not a second directory
	// listing inside the main pane.
	resp, fragment = f.htmxGet(t, "/"+f.repo+"/source?ref=main", "")
	if resp.StatusCode != 200 || !strings.Contains(fragment, `data-mode="overview"`) ||
		!strings.Contains(fragment, "<h1>Code browser</h1>") {
		t.Fatalf("branch crumb fragment = %d:\n%s", resp.StatusCode, fragment)
	}
	if !strings.Contains(body, `href="/`+f.repo+`/source?ref=main"`) {
		t.Fatalf("branch crumb does not target the code overview:\n%s", body)
	}

	// The branch root still has its own directory URL, used by the ".." row.
	resp, fragment = f.htmxGet(t, "/"+f.repo+"/tree/main", "")
	if resp.StatusCode != 200 || !strings.Contains(fragment, `data-mode="tree"`) ||
		!strings.Contains(fragment, "main.go") {
		t.Fatalf("root tree fragment = %d:\n%s", resp.StatusCode, fragment)
	}

	// A direct directory visit renders the same shell, with the folder open in
	// the tree and a link back to its parent.
	code, body = f.get("/" + f.repo + "/tree/main/internal")
	if code != 200 || !strings.Contains(body, `id="file-tree"`) ||
		!strings.Contains(body, "internal/run.go") || !strings.Contains(body, "..") {
		t.Fatalf("directory page = %d:\n%s", code, body)
	}
}

func TestCodeBrowserRefPickers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"README.md": "# refs\n"})
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "release notes"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main", "refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	// Search and the ref pickers share one row under the page header, and the
	// tag picker lists tags beside the branch picker.
	code, body := f.get("/" + f.repo + "/source")
	if code != 200 {
		t.Fatalf("code page = %d", code)
	}
	filters := body[strings.Index(body, `class="filters"`):]
	for _, want := range []string{
		`aria-label="Search code"`,
		`<span class="filter-label">Branch</span>`,
		`<span class="filter-label">Tag</span>`,
		`<option value="main" selected>main</option>`,
		`<option value="v1.0.0">v1.0.0</option>`,
	} {
		if !strings.Contains(filters, want) {
			t.Fatalf("ref picker row does not contain %q:\n%s", want, body)
		}
	}

	// Opening a tag selects it in the tag picker and leaves the branch picker
	// unclaimed rather than pretending the first branch is open.
	code, body = f.get("/" + f.repo + "/source?ref=v1.0.0")
	if code != 200 {
		t.Fatalf("tag page = %d", code)
	}
	filters = body[strings.Index(body, `class="filters"`):]
	for _, want := range []string{
		`<option value="v1.0.0" selected>v1.0.0</option>`,
		`<option value="" disabled selected>—</option>`,
	} {
		if !strings.Contains(filters, want) {
			t.Fatalf("tag page ref pickers do not contain %q:\n%s", want, body)
		}
	}
	if strings.Contains(filters, `<option value="main" selected>main</option>`) {
		t.Fatalf("branch picker claims main while a tag is open:\n%s", body)
	}
}

// Filter rows are one component: the same class, a visible label on every
// select, selects that apply on change, and a Search button for text. A new page
// should reuse this row instead of inventing a second shape.
func TestFilterRowsShareOneShape(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"README.md": "# filters\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	issues := f.issuesRepo(t, map[string]string{
		"issues/01M5JR2JK29KKMAA1T9MDNTPF1/issue.md": issueFile("Filter shape", "keenan", "open",
			"2026-10-22T21:00:00Z", []string{"bug"}, "body\n", "wilbur"),
	})
	if _, errs, err := f.git(issues, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("issues push: %s", errs)
	}

	for _, row := range []struct {
		path   string
		labels []string
	}{
		{"/" + f.repo + "/issues", []string{"Label", "Assignee"}},
		{"/" + f.repo + "/activity", []string{"Actor", "Assignee"}},
		{"/" + f.repo + "/source", []string{"Branch"}},
	} {
		code, body := f.get(row.path)
		if code != 200 {
			t.Fatalf("%s = %d", row.path, code)
		}
		at := strings.Index(body, `class="filters"`)
		if at < 0 {
			t.Fatalf("%s has no shared filter row", row.path)
		}
		filters := body[at:]
		for _, label := range row.labels {
			if !strings.Contains(filters, `<span class="filter-label">`+label+`</span>`) {
				t.Errorf("%s has an unlabeled %s dropdown:\n%s", row.path, label, body)
			}
		}
		if !strings.Contains(filters, "data-autosubmit") {
			t.Errorf("%s does not apply its selects on change", row.path)
		}
		if strings.Contains(filters, ">Filter<") {
			t.Errorf("%s still has its own Filter button", row.path)
		}
	}

	// Text search is the same button on every page: an icon and the word Search.
	for _, path := range []string{
		"/" + f.repo + "/issues",
		"/" + f.repo + "/changes",
		"/" + f.repo + "/search",
		"/" + f.repo + "/source",
	} {
		code, body := f.get(path)
		if code != 200 {
			t.Fatalf("%s = %d", path, code)
		}
		at := strings.Index(body, `class="filters"`)
		if at < 0 || !strings.Contains(body[at:], "Search</button>") {
			t.Errorf("%s does not end its search field with a Search button:\n%s", path, body)
		}
	}
}

func TestSourceBlobNamesItsLanguageAndEscapes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"main.go": "package main\n\n// <script>alert(1)</script>\nfunc main() {}\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	code, body := f.get("/" + f.repo + "/blob/main/main.go")
	if code != 200 {
		t.Fatalf("blob = %d", code)
	}
	if !strings.Contains(body, `data-highlight="go"`) {
		t.Fatalf("source did not name its language:\n%s", body[:min(len(body), 500)])
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("source blob executed a tag:\n%s", body)
	}
}

func TestActivityFeedIncludesIssuesAndFilters(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"README.md": "# activity\n"})
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "release notes"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main", "refs/tags/v1.0.0"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	issues := f.issuesRepo(t, issueFiles("01M5JR2JK29KKMAA1T9MDNTPE1", "Activity issue", "body\n"))
	if _, errs, err := f.git(issues, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("issues push: %s", errs)
	}

	_, body := f.get("/" + f.repo + "/activity")
	for _, want := range []string{"Activity issue", "opened issue", "v1.0.0", "released"} {
		if !strings.Contains(body, want) {
			t.Fatalf("activity feed does not show %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "committed") {
		t.Fatalf("activity feed still shows commits:\n%s", body)
	}
	_, body = f.get("/" + f.repo + "/activity?kind=issues")
	if !strings.Contains(body, "Activity issue") {
		t.Fatalf("issue filter dropped the issue:\n%s", body)
	}
	if strings.Contains(body, "v1.0.0") {
		t.Fatalf("issue filter kept a release:\n%s", body)
	}
	resp, fragment := f.htmxGet(t, "/"+f.repo+"/activity?kind=issues", "")
	if resp.StatusCode != 200 || !strings.Contains(fragment, `id="activity-feed"`) ||
		!strings.Contains(fragment, "Activity issue") {
		t.Fatalf("issue activity fragment = %d:\n%s", resp.StatusCode, fragment)
	}
}

// The syntax highlighter is a worker, and a browser will not start one served
// as HTML. A wrong URL falls through to the catch-all's 404 page, so this holds
// the worker and the route to the same path under /-/static/.
func TestPrismWorkerIsAServedStaticAsset(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	resp, err := http.Get(f.http.URL + "/-/static/prism-worker.js")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/-/static/prism-worker.js = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("prism-worker.js Content-Type = %q, want JavaScript", ct)
	}
	if code, _ := f.get("/static/prism-worker.js"); code != http.StatusNotFound {
		t.Fatalf("/static/prism-worker.js = %d, want the 404 the worker URL must not use", code)
	}
}

// Every script is a static asset: the page references it under /-/static/ and
// nothing is inlined into a template, so the CSP stays script-src 'self' and the
// script is editable as JavaScript rather than as a Go string. The passkey
// ceremony used to be the exception and is not one any more; its old URL is gone
// rather than kept as a second way to reach the same bytes.
func TestPasskeyScriptIsAStaticAsset(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.get("/-/static/auth.js")
	if code != 200 {
		t.Fatalf("/-/static/auth.js = %d", code)
	}
	if !strings.Contains(body, "navigator.credentials") {
		t.Fatalf("/-/static/auth.js is not the ceremony script:\n%s", body)
	}
	if code, _ := f.get("/auth.js"); code != 404 {
		t.Fatalf("/auth.js = %d, want 404: the script has one URL", code)
	}
	if _, page := f.get("/-/login"); !strings.Contains(page, `src="/-/static/auth.js"`) {
		t.Fatal("the page shell does not load the passkey script from /-/static/")
	}
}

// The filter row reads left to right on every surface: the chips and labelled
// dropdowns first, the search group last and against the right edge. A page with
// nothing to search puts its clear action in the same slot.
func TestFilterRowPutsFiltersBeforeSearch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"README.md": "# row\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	issues := f.issuesRepo(t, map[string]string{
		"issues/01M5JR2JK29KKMAA1T9MDNTPF1/issue.md": issueFile("Filter row", "keenan", "open",
			"2026-10-22T21:00:00Z", []string{"bug"}, "body\n", "wilbur"),
	})
	if _, errs, err := f.git(issues, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("issues push: %s", errs)
	}

	for _, row := range []struct {
		path  string
		chips bool
	}{
		{"/" + f.repo + "/issues", true},
		{"/" + f.repo + "/changes", true},
		{"/" + f.repo + "/activity?actor=keenan", true},
		{"/" + f.repo + "/source", false},
		{"/" + f.repo + "/search", false},
	} {
		code, body := f.get(row.path)
		if code != 200 {
			t.Fatalf("%s = %d", row.path, code)
		}
		at := strings.Index(body, `class="filters"`)
		if at < 0 {
			t.Fatalf("%s has no filter row", row.path)
		}
		line := body[at:]
		search := strings.Index(line, `class="filters-search"`)
		if search < 0 {
			t.Fatalf("%s has no right-aligned search group:\n%s", row.path, body)
		}
		if !strings.Contains(line[search:], `aria-label="Search`) &&
			!strings.Contains(line[search:], "Search</button>") &&
			!strings.Contains(line[search:], ">Clear</a>") {
			t.Fatalf("%s's right group holds no search or clear action:\n%s", row.path, body)
		}
		for _, left := range []string{`class="chips"`, `<span class="filter-label">`} {
			if i := strings.Index(line, left); i >= 0 && i > search {
				t.Fatalf("%s puts %q after the search group:\n%s", row.path, left, body)
			}
		}
		if row.chips && !strings.Contains(line[:search], `class="chips"`) {
			t.Fatalf("%s does not keep its chips in the filter row:\n%s", row.path, body)
		}
	}
}
