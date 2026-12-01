package server_test

// robots.txt and the sitemap are the crawl surface: the paths worth fetching,
// and the public repositories and pages behind them. These tests pin the two
// rules that matter: a private repository never appears in either, and a
// repository's own sitemap is the same document for a stranger and for an admin.

import (
	"encoding/xml"
	"net/http"
	"strings"
	"testing"

	"rodent.software/vole/forge/repo"
)

func TestRobotsTxtDescribesThePublicSurface(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	resp, body := f.browserGet(t, "/robots.txt", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("robots.txt = %d\n%s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("robots.txt content type = %q", ct)
	}
	for _, want := range []string{
		"User-agent: *",
		"Allow: /",
		"Disallow: /-/admin",
		"Disallow: /-/account",
		"Disallow: /*/settings",
		"Disallow: /*/issues/new",
		"Disallow: /*.git/",
		"Sitemap: " + f.http.URL + "/sitemap.xml",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("robots.txt is missing %q:\n%s", want, body)
		}
	}
	// Profiles are noindex pages, not disallowed ones: a crawler has to be able
	// to fetch them to see the request.
	for _, unwanted := range []string{"Disallow: /-/u\n", "Disallow: /-/u/"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("robots.txt hides a noindex page with %q:\n%s", unwanted, body)
		}
	}
}

func TestSitemapListsPublicRepositoriesAndPages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	private, err := f.srv.Repos.Create("secret", repo.CreateOptions{Owner: f.ownerID, Description: "private repo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(private); err != nil {
		t.Fatal(err)
	}

	resp, body := f.browserGet(t, "/sitemap.xml", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sitemap.xml = %d\n%s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/xml") {
		t.Fatalf("sitemap.xml content type = %q", ct)
	}
	for _, want := range []string{
		`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`,
		"<loc>" + f.http.URL + "/sitemap-pages.xml</loc>",
		"<loc>" + f.http.URL + "/demo/sitemap.xml</loc>",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("sitemap index is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "secret") {
		t.Fatalf("sitemap index names a private repository:\n%s", body)
	}

	// The answer belongs to the instance, not the session: an admin asking for
	// it must not add a private repository to a cacheable document.
	_, cookie := f.browserSession(t, f.ownerID)
	if _, signedIn := f.browserGet(t, "/sitemap.xml", cookie); strings.Contains(signedIn, "secret") {
		t.Fatalf("a signed-in sitemap names a private repository:\n%s", signedIn)
	}
	if code, _ := f.get("/secret/sitemap.xml"); code != http.StatusNotFound {
		t.Fatalf("private repository sitemap = %d, want 404", code)
	}
	resp, _ = f.browserGet(t, "/secret/sitemap.xml", cookie)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("signed-in private repository sitemap = %d, want 404", resp.StatusCode)
	}

	_, body = f.browserGet(t, "/sitemap-pages.xml", "")
	for _, want := range []string{
		"<loc>" + f.http.URL + "/</loc>",
		"<loc>" + f.http.URL + "/-/activity</loc>",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("page sitemap is missing %q:\n%s", want, body)
		}
	}
}

func TestRepoSitemapListsIssuesChangesAndReleases(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	work := workRepo(t, map[string]string{"readme.md": "sitemap\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %v\n%s", err, errs)
	}
	out, _, _ := runGit(t, work, "rev-parse", "HEAD")
	head := strings.TrimSpace(out)
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "first release\n"); err != nil {
		t.Fatalf("tag: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("tag push: %v\n%s", err, errs)
	}

	const issueID = "01M5JR2JK29KKMAA1T9MDNTS01"
	const changeID = "01M5JR2JK29KKMAA1T9MDNTS02"
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"issues/" + issueID + "/issue.md":    issueFile("Sitemap issue", "keenan", "open", "2026-10-22T21:00:00Z", []string{"web"}, "body\n"),
		"changes/" + changeID + "/change.md": requestFileTitled("Sitemap change", "main", head, "keenan", "body\n"),
	}, "sitemap fixtures"); err != nil {
		t.Fatalf("metadata push: %v", err)
	}

	resp, body := f.browserGet(t, "/"+f.repo+"/sitemap.xml", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("repository sitemap = %d\n%s", resp.StatusCode, body)
	}
	base := f.http.URL
	for _, want := range []string{
		`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`,
		"<loc>" + base + "/demo</loc>",
		"<loc>" + base + "/demo/activity</loc>",
		"<loc>" + base + "/demo/source</loc>",
		"<loc>" + base + "/demo/issues</loc>",
		"<loc>" + base + "/demo/issues/" + issueID + "</loc>",
		"<loc>" + base + "/demo/changes</loc>",
		"<loc>" + base + "/demo/changes/" + changeID + "</loc>",
		"<loc>" + base + "/demo/releases</loc>",
		"<loc>" + base + "/demo/releases/v1.0.0</loc>",
		"<loc>" + base + "/demo/commits/main</loc>",
		"<lastmod>",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("repository sitemap is missing %q:\n%s", want, body)
		}
	}

	var set struct {
		URLs []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal([]byte(body), &set); err != nil {
		t.Fatalf("repository sitemap is not XML: %v\n%s", err, body)
	}
	if len(set.URLs) < 9 {
		t.Fatalf("repository sitemap has %d URLs, want the repository, list, issue, change and release pages:\n%s", len(set.URLs), body)
	}
}
