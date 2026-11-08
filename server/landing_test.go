package server_test

// The home page's introduction is edited in place by an instance admin and
// committed to the instance repository. These tests cover the whole path: the
// card, the editor, the commit, the audit record, the render, and removing it.

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestHomeIntroductionIsEditedInPlace(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.instanceRepo(t, map[string][]byte{"README.md": []byte("theme notes\n")})
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	// An admin with no introduction still gets the card, so the page invites the
	// first edit instead of showing an empty column.
	_, body := f.browserGet(t, "/", cookie)
	for _, want := range []string{
		`class="panel readme-card"`, `href="/?edit=1#readme"`, "no introduction yet",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("empty home card is missing %q:\n%s", want, body)
		}
	}

	// The editor opens on the same page, with the form that saves it.
	resp, body := f.browserGet(t, "/?edit=1", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("edit mode = %d:\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{
		`action="/"`, `name="intro"`, `name="csrf"`, "Markdown", "Cancel",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("edit mode is missing %q:\n%s", want, body)
		}
	}

	form := url.Values{
		"csrf":  {sess.CSRF},
		"intro": {"# Start here\n\nBegin with the [guide](/docs) and the issues.\n\n<script>alert(1)</script>"},
	}
	resp, _ = f.browserPost(t, "/", cookie, form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/" {
		t.Fatalf("save = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	_, body = f.get("/")
	for _, want := range []string{
		"<h1>Vole</h1>",
		`class="panel readme-card"`, `class="md readme-body"`,
		"<h1>Start here</h1>", `href="/docs"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("home is missing %q after the save:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<script>alert") {
		t.Fatalf("the introduction was not sanitized:\n%s", body)
	}

	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "web.home.intro") {
		t.Fatalf("the introduction change was not audited:\n%s", audit)
	}
	// The text is in the repository, and the commit is its history.
	m, err := f.srv.Repos.Open(f.cfg.InstanceRepo)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := m.Git().BlobAt("refs/heads/"+m.DefaultBranch, "profile/README.md")
	if err != nil || !strings.Contains(string(saved), "# Start here") {
		t.Fatalf("profile/README.md = %q, %v", saved, err)
	}

	// An empty form removes the card's body, and for a visitor the card itself.
	form.Set("intro", "")
	if resp, _ := f.browserPost(t, "/", cookie, form); resp.StatusCode != 303 {
		t.Fatalf("clear = %d", resp.StatusCode)
	}
	_, body = f.get("/")
	if strings.Contains(body, "<h1>Start here</h1>") {
		t.Fatalf("clearing the introduction did not remove it:\n%s", body)
	}
	if strings.Contains(body, `readme-card`) {
		t.Fatalf("a visitor sees an empty introduction card:\n%s", body)
	}
	if _, err := m.Git().BlobAt("refs/heads/"+m.DefaultBranch, "profile/README.md"); err == nil {
		t.Fatal("clearing the introduction left profile/README.md in the repository")
	}
}

func TestHomeIntroEditIsInstanceAdminOnly(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)
	sess, cookie := f.browserSession(t, f.writerID)

	_, body := f.browserGet(t, "/?edit=1", cookie)
	for _, unwanted := range []string{`name="intro"`, `href="/?edit=1#readme"`} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("a non-admin got %q:\n%s", unwanted, body)
		}
	}
	form := url.Values{"csrf": {sess.CSRF}, "intro": {"# Hijacked"}}
	resp, _ := f.browserPost(t, "/", cookie, form)
	if resp.StatusCode != 404 {
		t.Fatalf("non-admin save = %d, want 404", resp.StatusCode)
	}
	_, body = f.get("/")
	if strings.Contains(body, "Hijacked") {
		t.Fatalf("a non-admin changed the introduction:\n%s", body)
	}
}

// A rejected save reopens the editor with the submitted text, so a paragraph the
// admin pasted does not have to be pasted a second time.
func TestHomeIntroRejectsWhatItCannotSave(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.instanceRepo(t, map[string][]byte{"README.md": []byte("theme notes\n")})
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	long := "MARKER" + strings.Repeat("a", 20000)
	form := url.Values{"csrf": {sess.CSRF}, "intro": {long}}
	resp, body := f.browserPost(t, "/", cookie, form)
	if resp.StatusCode != 400 || !strings.Contains(body, "longer than 20000 bytes") {
		t.Fatalf("long introduction = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "MARKER") || !strings.Contains(body, `name="intro"`) {
		t.Fatalf("a rejected save lost the submitted text or the editor:\n%s", body)
	}
}

func TestHomeIntroIsNotOnSearchResults(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.instanceRepo(t, map[string][]byte{"README.md": []byte("theme notes\n")})
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	form := url.Values{"csrf": {sess.CSRF}, "intro": {"# Start here"}}
	if resp, _ := f.browserPost(t, "/", cookie, form); resp.StatusCode != 303 {
		t.Fatalf("save = %d", resp.StatusCode)
	}

	_, body := f.get("/?q=nothing-matches-this")
	if !strings.Contains(body, "No repositories match") {
		t.Fatalf("search did not render its empty state:\n%s", body)
	}
	if strings.Contains(body, "<h1>Start here</h1>") || strings.Contains(body, `readme-card`) {
		t.Fatalf("search results carry the landing introduction:\n%s", body)
	}
}
