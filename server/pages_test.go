package server_test

// Site hosting end to end: a branch pushed over SSH is served as a website on its
// own hostname, with no export step and no restart.

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/config"
)

const pagesDomain = "pages.test"

// noRedirect is a client that reports a redirect instead of chasing it. The
// default client would drop the site's Host header on the way, which turns a
// redirect test into a test of the forge UI.
var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

func pagesFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, func(c *config.Config) {
		c.PagesDomain = pagesDomain
		c.PagesRef = "pages"
		c.PagesProcs = 2
		c.PagesCacheBytes = 1 << 20
	})
}

// siteGet requests a page from a site host while still talking to the test
// listener, which is what a real request with a Host header does.
func (f *fixture) siteGet(host, path string, headers ...[2]string) (int, string, http.Header) {
	f.t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.http.URL+path, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Host = host
	for _, h := range headers {
		req.Header.Set(h[0], h[1])
	}
	// No redirect following: a 301 is part of the contract being tested.
	resp, err := noRedirect.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), resp.Header
}

// pushPages commits files to the site branch, the way a user would.
func (f *fixture) pushPages(t *testing.T, files map[string]string) {
	t.Helper()
	work := workRepo(t, files)
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/pages"); err != nil {
		t.Fatalf("push pages: %v\n%s", err, errs)
	}
}

func TestSiteIsServedFromThePushedBranch(t *testing.T) {
	t.Parallel()
	f := pagesFixture(t)
	f.publish(f.repo)
	f.pushPages(t, map[string]string{
		"index.html":       "<!doctype html><h1>hello site</h1>\n",
		"assets/style.css": "body { color: #123 }\n",
		"docs/index.html":  "<p>docs home</p>\n",
	})

	host := f.repo + "." + pagesDomain
	code, body, hdr := f.siteGet(host, "/")
	if code != 200 {
		t.Fatalf("GET / = %d: %s", code, body)
	}
	if !strings.Contains(body, "hello site") {
		t.Fatalf("index body = %q", body)
	}
	if ct := hdr.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if hdr.Get("ETag") == "" || hdr.Get("Last-Modified") == "" {
		t.Fatalf("missing validators: ETag=%q Last-Modified=%q", hdr.Get("ETag"), hdr.Get("Last-Modified"))
	}
	if code, body, hdr := f.siteGet(host, "/assets/style.css"); code != 200 ||
		!strings.HasPrefix(hdr.Get("Content-Type"), "text/css") {
		t.Fatalf("css = %d %q (%q)", code, hdr.Get("Content-Type"), body)
	}
	// A directory URL without its slash redirects, so relative links keep working.
	if code, _, hdr := f.siteGet(host, "/docs"); code != http.StatusMovedPermanently || hdr.Get("Location") != "/docs/" {
		t.Fatalf("GET /docs = %d %q", code, hdr.Get("Location"))
	}
	if code, body, _ := f.siteGet(host, "/docs/"); code != 200 || !strings.Contains(body, "docs home") {
		t.Fatalf("GET /docs/ = %d %q", code, body)
	}

	// The forge UI keeps its own host: the site only owns its subdomain.
	if code, body := f.get("/" + f.repo); code != 200 || !strings.Contains(body, f.repo) {
		t.Fatalf("forge UI on the plain host = %d", code)
	}
}

// TestHeaderOffersSiteOnlyAfterADeploy: the Site link is a promise the instance
// can keep. Before the pages branch exists it would lead to a 404, so the
// repository header does not offer it; after the first deploy it appears on
// every repository tab.
func TestHeaderOffersSiteOnlyAfterADeploy(t *testing.T) {
	t.Parallel()
	f := pagesFixture(t)
	f.publish(f.repo)

	if code, body := f.get("/" + f.repo); code != 200 || strings.Contains(body, "Site</a>") {
		t.Fatalf("header offers Site before a deploy: %d", code)
	}

	f.pushPages(t, map[string]string{"index.html": "hello\n"})

	want := "http://" + f.repo + "." + pagesDomain
	code, body := f.get("/" + f.repo + "/source")
	if code != 200 {
		t.Fatalf("GET code = %d", code)
	}
	if !strings.Contains(body, `href="`+want+`"`) || !strings.Contains(body, "Site</a>") {
		t.Fatalf("code header does not link the deployed site %q", want)
	}
	for _, attr := range []string{`target="_blank"`, `rel="noopener noreferrer"`} {
		if !strings.Contains(body, attr) {
			t.Fatalf("code header Site link is missing %q", attr)
		}
	}
}

// TestHomeCardOffersSiteOnlyAfterADeploy keeps the home card's Site link in
// step with the repository header: it appears only when the site branch exists
// and opens the deployed site in a new tab.
func TestHomeCardOffersSiteOnlyAfterADeploy(t *testing.T) {
	t.Parallel()
	f := pagesFixture(t)
	f.publish(f.repo)

	if _, body := f.get("/"); strings.Contains(body, `repo-site`) || strings.Contains(body, ">Site</a>") {
		t.Fatalf("home card offers Site before a deploy:\n%s", body)
	}

	f.pushPages(t, map[string]string{"index.html": "hello\n"})

	want := "http://" + f.repo + "." + pagesDomain
	_, body := f.get("/")
	for _, need := range []string{
		`class="button secondary compact repo-site"`, `href="` + want + `"`,
		`target="_blank"`, `rel="noopener noreferrer"`,
	} {
		if !strings.Contains(body, need) {
			t.Fatalf("home card is missing %q for the deployed site:\n%s", need, body)
		}
	}
}

// TestSitePushIsLiveWithinFiveSeconds checks that a push is live within five
// seconds, and it is measured rather than assumed: push, then poll the site.
func TestSitePushIsLiveWithinFiveSeconds(t *testing.T) {
	t.Parallel()
	f := pagesFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"index.html": "version one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/pages"); err != nil {
		t.Fatalf("push v1: %v\n%s", err, errs)
	}

	host := f.repo + "." + pagesDomain
	if code, body, _ := f.siteGet(host, "/"); code != 200 || !strings.Contains(body, "version one") {
		t.Fatalf("v1 = %d %q", code, body)
	}

	// Second push from the same working copy: a site branch is a branch, so it
	// moves by fast-forward as usual.
	if err := os.WriteFile(filepath.Join(work, "index.html"), []byte("version two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatalf("add: %s", errs)
	}
	if _, errs, err := runGit(t, work, "commit", "-qm", "v2"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/pages"); err != nil {
		t.Fatalf("push v2: %v\n%s", err, errs)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		code, body, _ := f.siteGet(host, "/")
		if code == 200 && strings.Contains(body, "version two") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the pushed site was not live within 5s; still serving %q", body)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestSiteConditionalRequests(t *testing.T) {
	t.Parallel()
	f := pagesFixture(t)
	f.publish(f.repo)
	f.pushPages(t, map[string]string{"index.html": "conditional\n"})
	host := f.repo + "." + pagesDomain

	code, _, hdr := f.siteGet(host, "/")
	if code != 200 {
		t.Fatalf("first GET = %d", code)
	}
	etag := hdr.Get("ETag")
	code, body, _ := f.siteGet(host, "/", [2]string{"If-None-Match", etag})
	if code != http.StatusNotModified || body != "" {
		t.Fatalf("If-None-Match = %d with %d bytes, want an empty 304", code, len(body))
	}
	code, _, _ = f.siteGet(host, "/", [2]string{"If-Modified-Since", hdr.Get("Last-Modified")})
	if code != http.StatusNotModified {
		t.Fatalf("If-Modified-Since = %d, want 304", code)
	}
}

func TestSiteIsNotAnEscapeHatch(t *testing.T) {
	t.Parallel()
	f := pagesFixture(t)
	f.publish(f.repo)
	f.pushPages(t, map[string]string{"index.html": "safe\n"})
	host := f.repo + "." + pagesDomain

	for _, path := range []string{
		"/../../etc/passwd",
		"/%2e%2e/%2e%2e/etc/passwd",
		"/../../../home/keenan/.ssh/id_ed25519",
	} {
		if code, body, _ := f.siteGet(host, path); code != http.StatusNotFound {
			t.Fatalf("GET %q = %d, body %q", path, code, body)
		}
	}
}

func TestSiteNeedsAPublicRepositoryAndAReferencedBranch(t *testing.T) {
	t.Parallel()
	f := pagesFixture(t)
	// Published, but no pages branch yet.
	f.publish(f.repo)
	host := f.repo + "." + pagesDomain
	if code, _, _ := f.siteGet(host, "/"); code != http.StatusNotFound {
		t.Fatalf("no pages branch = %d, want 404", code)
	}

	// A site branch on a private repository is not served: an anonymous reader
	// has no way to authenticate, so 404 rather than a login that cannot exist.
	f.pushPages(t, map[string]string{"index.html": "private\n"})
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.Default = "none"
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	// Site visibility is resolved once per memo window (one second), so the
	// change lands within that window rather than on the very next request.
	time.Sleep(1100 * time.Millisecond)
	if code, _, _ := f.siteGet(host, "/"); code != http.StatusNotFound {
		t.Fatalf("private repo site = %d, want 404", code)
	}

	// An unknown site name answers the same way.
	if code, _, _ := f.siteGet("nosuchrepo."+pagesDomain, "/"); code != http.StatusNotFound {
		t.Fatalf("unknown repo site = %d, want 404", code)
	}
}

// TestHomeCardPlacesUpdatedInTheTopRowAndSiteWithTheChips keeps the card's
// metadata where the rest of the card can be scanned: the update age stays in
// the top-right corner, and the Site link sits inline with the other chips.
func TestHomeCardPlacesUpdatedInTheTopRowAndSiteWithTheChips(t *testing.T) {
	t.Parallel()
	f := pagesFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"README.md": "readme\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push commit: %v\n%s", err, errs)
	}
	f.pushPages(t, map[string]string{"index.html": "hello\n"})

	_, body := f.get("/")
	start := strings.Index(body, `class="repo-card`)
	if start < 0 {
		t.Fatalf("home has no repository card:\n%s", body)
	}
	end := strings.Index(body[start:], `</article>`)
	if end < 0 {
		t.Fatalf("home repository card is not closed:\n%s", body)
	}
	card := body[start : start+end]
	top := strings.Index(card, `class="repo-card-top"`)
	foot := strings.Index(card, `class="repo-card-foot"`)
	chips := strings.Index(card, `class="repo-chips"`)
	meta := strings.Index(card, `class="repo-card-meta"`)
	updated := strings.Index(card, `class="repo-updated"`)
	site := strings.Index(card, `repo-site`)
	if top < 0 || foot < 0 || chips < 0 || meta < 0 || updated < 0 || site < 0 {
		t.Fatalf("card is missing layout markers:\n%s", card)
	}
	if updated < top || updated > foot {
		t.Fatalf("Updated is not in the card top row:\n%s", card)
	}
	if site < chips || site > meta {
		t.Fatalf("Site is not inline with the card chips:\n%s", card)
	}
}
