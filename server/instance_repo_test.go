package server_test

// The instance repository is the ".github" idea: fixed paths in one private
// repository, read as data. These tests cover the files that reach a page, the
// static handler, the private README audience, and the admin scaffold.

import (
	"net/url"
	"strings"
	"testing"
)

func TestInstanceRepoSuppliesThePage(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.instanceRepo(t, map[string][]byte{
		"profile/README.md":         []byte("# From the repo\n\nCustom words."),
		"profile/private/README.md": []byte("# Members only\n\nInternal words."),
		"profile/custom.css":        []byte(":root { --accent: #ff0000; }\n"),
		"profile/favicon.svg":       []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
		"assets/logo.png":           []byte("PNG"),
		"assets/evil.js":            []byte("alert(1)"),
	})

	_, body := f.get("/")
	for _, want := range []string{
		"From the repo", "Custom words.",
		`href="/static/custom/profile/custom.css?v=`,
		`href="/static/custom/profile/favicon.svg?v=`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("home is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Members only") {
		t.Fatalf("the private README leaked to an anonymous viewer:\n%s", body)
	}

	// A signed-in viewer gets the private README instead of the public one.
	_, cookie := f.browserSession(t, f.ownerID)
	_, signed := f.browserGet(t, "/", cookie)
	if !strings.Contains(signed, "Members only") || strings.Contains(signed, "Custom words.") {
		t.Fatalf("signed-in home did not use the private README:\n%s", signed)
	}

	resp, css := f.get("/static/custom/profile/custom.css")
	if resp != 200 || !strings.Contains(css, "--accent") {
		t.Fatalf("custom.css = %d %q", resp, css)
	}
	resp, png := f.get("/static/custom/assets/logo.png")
	if resp != 200 || png != "PNG" {
		t.Fatalf("asset = %d %q", resp, png)
	}
	// A same-origin script is not an asset.
	if resp, _ := f.get("/static/custom/assets/evil.js"); resp != 404 {
		t.Fatalf("a script under assets/ = %d, want 404", resp)
	}
}

func TestInstanceThemesAppearInAppearance(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.instanceRepo(t, map[string][]byte{
		"profile/themes/index.json": []byte(`{"themes":[
			{"id":"acme-ocean","name":"Acme Ocean"},
			{"id":"acme-paper","name":"Acme Paper"}
		]}`),
		"profile/themes/acme-ocean.css": []byte(`:root[data-theme="acme-ocean"] { color-scheme: dark; --accent: #38bdf8; }`),
		"profile/themes/acme-paper.css": []byte(`:root[data-theme="acme-paper"] { color-scheme: light; --accent: #9a5b13; }`),
		"profile/themes/unlisted.css":   []byte(`:root[data-theme="unlisted"] { --accent: red; }`),
	})

	_, cookie := f.browserSession(t, f.ownerID)
	resp, account := f.browserGet(t, "/account", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("/account = %d", resp.StatusCode)
	}
	for _, want := range []string{
		`<optgroup label="This instance">`,
		`value="acme-ocean"`, `Acme Ocean`,
		`value="acme-paper"`, `Acme Paper`,
		`data-themes="acme-ocean,acme-paper"`,
		`href="/static/custom/themes/acme-ocean.css?v=`,
		`href="/static/custom/themes/acme-paper.css?v=`,
	} {
		if !strings.Contains(account, want) {
			t.Errorf("Account is missing %q:\n%s", want, account)
		}
	}
	if strings.Contains(account, `value="unlisted"`) {
		t.Error("a stylesheet without a manifest entry became a picker option")
	}

	code, css := f.get("/static/custom/themes/acme-ocean.css")
	if code != 200 || !strings.Contains(css, "#38bdf8") {
		t.Fatalf("theme stylesheet = %d %q", code, css)
	}
	if code, _ := f.get("/static/custom/themes/unlisted.css"); code != 404 {
		t.Fatalf("an unlisted theme file = %d, want 404", code)
	}
}

func TestInstanceRepoIsListedLikeAnyOtherRepository(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	f.instanceRepo(t, map[string][]byte{
		"profile/README.md": []byte("What this forge is for."),
	})
	f.publish(f.cfg.InstanceRepo)

	_, body := f.get("/")
	if !strings.Contains(body, `href="/r/`+f.cfg.InstanceRepo+`"`) {
		t.Fatalf("the instance repository is missing from the repository list:\n%s", body)
	}
	if !strings.Contains(body, `href="/r/demo"`) {
		t.Fatalf("the project repository disappeared:\n%s", body)
	}
}

func TestAdminCreatesTheInstanceRepository(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/admin?tab=configuration", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `action="/admin/instance/repo"`) ||
		!strings.Contains(body, "does not exist yet") {
		t.Fatalf("configuration tab has no create action = %d:\n%s", resp.StatusCode, body)
	}
	resp, _ = f.browserPost(t, "/admin/instance/repo", cookie, url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/admin?tab=configuration&created=1" {
		t.Fatalf("create = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	m, err := f.srv.Repos.Open(f.cfg.InstanceRepo)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := m.Git().BlobAt("refs/heads/"+m.DefaultBranch, "profile/README.md")
	if err != nil || !strings.Contains(string(blob), "landing page introduction") {
		t.Fatalf("scaffold profile/README.md = %q, %v", blob, err)
	}
	_, body = f.browserGet(t, "/admin?tab=configuration", cookie)
	if !strings.Contains(body, "Loaded from") {
		t.Fatalf("configuration tab does not show the loaded repository:\n%s", body)
	}
	// The scaffolded introduction is on the home page.
	if _, home := f.get("/"); !strings.Contains(home, "landing page introduction") {
		t.Fatalf("home does not read the scaffolded introduction:\n%s", home)
	}
}

func TestHomeHasNoIntroEditorWithoutTheInstanceRepo(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	_, body := f.browserGet(t, "/?edit=1", cookie)
	if strings.Contains(body, `name="intro"`) || strings.Contains(body, `href="/?edit=1#readme"`) {
		t.Fatalf("an editor appeared without an instance repository:\n%s", body)
	}
	if !strings.Contains(body, "Admin Configuration") {
		t.Fatalf("home does not say where to set up customization:\n%s", body)
	}
}

// The in-page editor always writes the public README, even when a signed-in
// admin is looking at the private one. Saving the private text into the public
// file would publish it.
func TestHomeEditorWritesThePublicReadme(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.instanceRepo(t, map[string][]byte{
		"profile/README.md":         []byte("# Public"),
		"profile/private/README.md": []byte("# Members only"),
	})
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	_, body := f.browserGet(t, "/?edit=1", cookie)
	if !strings.Contains(body, "# Public") || strings.Contains(body, "# Members only") {
		t.Fatalf("the editor did not open the public README:\n%s", body)
	}
	form := url.Values{"csrf": {sess.CSRF}, "intro": {"# New public"}}
	if resp, _ := f.browserPost(t, "/", cookie, form); resp.StatusCode != 303 {
		t.Fatalf("save = %d", resp.StatusCode)
	}
	// Signed-in viewers still see the private README; anonymous viewers see the
	// public one that was just written.
	_, signed := f.browserGet(t, "/", cookie)
	if !strings.Contains(signed, "Members only") || strings.Contains(signed, "New public") {
		t.Fatalf("signed-in home = %s", signed)
	}
	_, anon := f.get("/")
	if !strings.Contains(anon, "New public") {
		t.Fatalf("anonymous home did not show the public README:\n%s", anon)
	}
}
