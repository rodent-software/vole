package web

// robots.txt and the sitemap.
//
// A crawler asks two questions: which paths are worth fetching, and where the
// public pages are. robots.txt answers the first; the sitemap answers the second.
// The sitemap is a tree of files rather than one document because a forge grows
// past what one URL set may hold, and a crawler fetches only the parts it needs.
//
// Every URL here is built from the anonymous read rule, never from the viewer's
// session. A sitemap is cacheable by a shared proxy, and an instance admin who
// asks for one must not put a private repository's name into what everyone else
// receives. Account profiles are deliberately absent: /u and /u/{name} carry
// <meta name="robots" content="noindex">, and a robots.txt Disallow would hide
// that request from the crawler that has to read it.

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/index"
)

const (
	sitemapNS = "http://www.sitemaps.org/schemas/sitemap/0.9"
	// sitemapMaxURLs is the protocol's limit for one file. A repository past it
	// is truncated and the event is logged rather than split: the alternative is
	// a second layer of pagination that an instance this size needs everywhere,
	// not just here.
	sitemapMaxURLs = 50000
	// sitemapCacheControl lets a proxy reuse the answer while a new issue or
	// release lands. The window is short because the sitemap is how a crawler
	// learns about those pages in the first place.
	sitemapCacheControl = "public, max-age=300"
)

type sitemapURLSet struct {
	XMLName xml.Name     `xml:"urlset"`
	XMLNS   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

type sitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

type sitemapIndex struct {
	XMLName  xml.Name     `xml:"sitemapindex"`
	XMLNS    string       `xml:"xmlns,attr"`
	Sitemaps []sitemapRef `xml:"sitemap"`
}

type sitemapRef struct {
	Loc string `xml:"loc"`
}

// Robots serves GET /robots.txt. The public surface is allowed by default and the
// account, administration, write and fragment paths are closed; a crawler that
// follows a link into a settings form or a live fragment is wasting a request
// that could have been a page. The sitemap line points at the index, which is
// the discoverable list of repositories, issues, changes, releases and code.
func (w *Web) Robots(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
	rw.Header().Set("Cache-Control", "public, max-age=3600")
	fmt.Fprintf(rw, `User-agent: *
Allow: /

# The forge's own pages live under /-/.
Disallow: /-/account
Disallow: /-/admin
Disallow: /-/login
Disallow: /-/register
Disallow: /-/invite
Disallow: /-/users
Disallow: /-/dev/
Disallow: /-/repos/new
Disallow: /-/runners
Disallow: /-/healthz
Disallow: /-/search/

# Repository writes, fragments and machine-readable responses.
Disallow: /*.git/
Disallow: /*/live
Disallow: /*/raw/
Disallow: /*/comment-form
Disallow: /*/compare
Disallow: /*/search
Disallow: /*/issues/new
Disallow: /*/issues/*/edit
Disallow: /*/changes/new
Disallow: /*/changes/*/edit
Disallow: /*/changes/*/files
Disallow: /*/changes/*/commits
Disallow: /*/changes/*/runs
Disallow: /*/changes/*/live
Disallow: /*/releases/new
Disallow: /*/releases/edit
Disallow: /*/releases/*/archive.tar
Disallow: /*/releases/*/archive.tar.gz
Disallow: /*/releases/*/artifacts/
Disallow: /*/releases/*/attach
Disallow: /*/runs
Disallow: /*/workflows/
Disallow: /*/locks
Disallow: /*/settings

# /-/u and /-/u/{name} stay crawlable on purpose: those pages ask for noindex, and
# a crawler cannot see that request through a Disallow line.
Sitemap: %s/sitemap.xml
`, w.canonicalBase(r))
}

// SitemapIndex serves GET /sitemap.xml: the instance-wide pages in one child and
// each public repository in another. A private repository is absent, not listed
// and refused, because the URL itself is the disclosure.
func (w *Web) SitemapIndex(rw http.ResponseWriter, r *http.Request) {
	base := w.canonicalBase(r)
	entries, err := w.publicRepos()
	if err != nil {
		w.serverError(rw, r, "sitemap: "+err.Error())
		return
	}
	sitemaps := make([]sitemapRef, 0, len(entries)+1)
	sitemaps = append(sitemaps, sitemapRef{Loc: base + "/sitemap-pages.xml"})
	for _, e := range entries {
		sitemaps = append(sitemaps, sitemapRef{
			Loc: base + "/" + url.PathEscape(e.Name) + "/sitemap.xml",
		})
	}
	if len(sitemaps) > sitemapMaxURLs {
		if w.Logger != nil {
			w.Logger("sitemap: %d public repositories; keeping the first %d", len(entries), sitemapMaxURLs-1)
		}
		sitemaps = sitemaps[:sitemapMaxURLs]
	}
	w.writeSitemap(rw, sitemapIndex{XMLNS: sitemapNS, Sitemaps: sitemaps})
}

// SitemapPages serves GET /sitemap-pages.xml: the public destinations that do
// not belong to a repository. The profile directory and a profile are absent;
// they are public pages that ask not to be indexed.
func (w *Web) SitemapPages(rw http.ResponseWriter, r *http.Request) {
	base := w.canonicalBase(r)
	w.writeSitemap(rw, sitemapURLSet{XMLNS: sitemapNS, URLs: []sitemapURL{
		{Loc: base + "/"},
		{Loc: base + "/-/repos"},
		{Loc: base + "/-/activity"},
	}})
}

// RepoSitemap serves GET /{name}/sitemap.xml. It uses the anonymous read rule,
// not w.open, so a signed-in maintainer or admin gets the same file as everyone
// else and a private repository's sitemap is a 404 rather than a session-scoped
// document that a proxy could hand to a stranger.
func (w *Web) RepoSitemap(rw http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	m, err := w.Repos.Meta(name)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.Can("", access.Read) {
		w.notFound(rw, r)
		return
	}
	if w.Index == nil {
		w.serverError(rw, r, "sitemap: the index is unavailable")
		return
	}
	entry, err := w.Index.Get(name)
	if err != nil {
		w.serverError(rw, r, "sitemap: "+err.Error())
		return
	}
	if err := w.ensureIndex(memoOf(r), m); err != nil {
		w.serverError(rw, r, "sitemap: cannot read metadata: "+err.Error())
		return
	}

	base := w.canonicalBase(r)
	root := "/" + url.PathEscape(entry.Name)
	headMod := sitemapUnix(entry.HeadWhen)
	urls := []sitemapURL{
		{Loc: base + root, LastMod: headMod},
		{Loc: base + root + "/activity", LastMod: headMod},
		{Loc: base + root + "/source", LastMod: headMod},
		{Loc: base + root + "/issues"},
		{Loc: base + root + "/changes"},
		{Loc: base + root + "/releases", LastMod: headMod},
	}
	if entry.DefaultBranch != "" && entry.HeadSHA != "" {
		urls = append(urls, sitemapURL{
			Loc:     base + root + "/commits/" + url.PathEscape(entry.DefaultBranch),
			LastMod: headMod,
		})
	}

	// Releases first: the detail pages are the ones a search result is most
	// likely to want, so a repository close to the URL limit keeps them.
	tags, err := w.Index.Tags(entry.ID, 0)
	if err != nil {
		w.serverError(rw, r, "sitemap: cannot read releases: "+err.Error())
		return
	}
	for _, t := range tags {
		urls = append(urls, sitemapURL{
			Loc:     base + root + "/releases/" + url.PathEscape(t.Name),
			LastMod: sitemapUnix(t.When),
		})
	}

	issues, err := w.Index.Issues(entry.ID, index.Filter{})
	if err != nil {
		w.serverError(rw, r, "sitemap: cannot read issues: "+err.Error())
		return
	}
	for _, iss := range issues {
		urls = append(urls, sitemapURL{
			Loc:     base + root + "/issues/" + url.PathEscape(iss.ID),
			LastMod: sitemapTime(iss.Updated),
		})
	}

	requests, err := w.Index.Requests(entry.ID, index.RequestFilter{})
	if err != nil {
		w.serverError(rw, r, "sitemap: cannot read changes: "+err.Error())
		return
	}
	for _, req := range requests {
		urls = append(urls, sitemapURL{
			Loc:     base + root + "/changes/" + url.PathEscape(req.ID),
			LastMod: sitemapTime(req.Updated),
		})
	}

	if len(urls) > sitemapMaxURLs {
		if w.Logger != nil {
			w.Logger("sitemap: %s has %d URLs; keeping the first %d", entry.Name, len(urls), sitemapMaxURLs)
		}
		urls = urls[:sitemapMaxURLs]
	}
	w.writeSitemap(rw, sitemapURLSet{XMLNS: sitemapNS, URLs: urls})
}

// publicRepos returns the repositories an anonymous reader can open. It reads the
// ACL rather than the request's principal, so the answer does not depend on who
// asked.
func (w *Web) publicRepos() ([]index.Entry, error) {
	if w.Index == nil {
		return nil, fmt.Errorf("the index is unavailable")
	}
	entries, err := w.Index.List()
	if err != nil {
		return nil, err
	}
	public := make([]index.Entry, 0, len(entries))
	for _, e := range entries {
		if w.Repos.Public(e.Name) {
			public = append(public, e)
		}
	}
	return public, nil
}

// writeSitemap renders a url set or an index. The body is built before the
// headers are set so an encoding error is a 500 rather than a truncated XML
// document that a crawler would remember as the sitemap.
func (w *Web) writeSitemap(rw http.ResponseWriter, v any) {
	body, err := xml.MarshalIndent(v, "", "  ")
	if err != nil {
		if w.Logger != nil {
			w.Logger("sitemap: %v", err)
		}
		http.Error(rw, "The sitemap could not be rendered.", http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "application/xml; charset=utf-8")
	rw.Header().Set("Cache-Control", sitemapCacheControl)
	_, _ = rw.Write([]byte(xml.Header))
	_, _ = rw.Write(body)
	_, _ = rw.Write([]byte("\n"))
}

// sitemapTime formats a page timestamp. An empty value is omitted by the URL
// struct rather than written as the zero time, which is not a date a crawler can
// compare.
func sitemapTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func sitemapUnix(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).UTC().Format(time.RFC3339)
}
