package server_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/repo"
)

// A forge URL is shared in chat and mail, so every page needs the same preview
// metadata a documentation site has: a description, a canonical URL, and the
// Open Graph and Twitter tags link unfurlers read.
func TestPagesCarryLinkPreviewMetadata(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.InstanceName = "Acme Forge" })
	f.publish(f.repo)
	f.instanceRepo(t, map[string][]byte{
		"profile/README.md": []byte("# Welcome\n\n*A forge for Acme.*\n\nMore detail stays off the card."),
	})
	base := f.http.URL
	card := base + "/-/static/social-card.png"

	_, body := f.get("/")
	for _, want := range []string{
		`<meta name="description" content="A forge for Acme.">`,
		`<link rel="canonical" href="` + base + `/">`,
		`<meta property="og:type" content="website">`,
		`<meta property="og:site_name" content="Acme Forge">`,
		`<meta property="og:title" content="Acme Forge">`,
		`<meta property="og:description" content="A forge for Acme.">`,
		`<meta property="og:url" content="` + base + `/">`,
		`<meta property="og:image" content="` + card + `">`,
		`<meta property="og:image:width" content="1200">`,
		`<meta property="og:image:height" content="630">`,
		`<meta property="og:image:alt" content="Vole — The forge that lives in your Git repo.">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="Acme Forge">`,
		`<meta name="twitter:description" content="A forge for Acme.">`,
		`<meta name="twitter:image" content="` + card + `">`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("home is missing %q:\n%s", want, body)
		}
	}

	// A repository page uses the repository description, its own path, and its
	// own page title rather than the instance introduction.
	_, body = f.get("/demo")
	for _, want := range []string{
		`<meta name="description" content="demo repo">`,
		`<link rel="canonical" href="` + base + `/demo">`,
		`<meta property="og:title" content="demo · Acme Forge">`,
		`<meta property="og:description" content="demo repo">`,
		`<meta property="og:url" content="` + base + `/demo">`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("repository page is missing %q:\n%s", want, body)
		}
	}

	// Search and filter queries do not become the canonical document URL.
	_, body = f.get("/?q=demo")
	if !strings.Contains(body, `<link rel="canonical" href="`+base+`/">`) {
		t.Fatalf("search results have no stable canonical URL:\n%s", body)
	}

	// The fallback description still fills the tags on an instance with no
	// introduction repository.
	plain := newFixture(t)
	_, body = plain.get("/")
	if !strings.Contains(body, `<meta name="description" content="`+defaultDescriptionForTest+`">`) {
		t.Fatalf("home without an introduction has no fallback description:\n%s", body)
	}
}

const defaultDescriptionForTest = "A self-hosted Git forge for code, issues, change requests, CI, releases, and sites."

func TestSocialMetadataEscapesRepositoryDescription(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	quoted, err := f.srv.Repos.Create("quoted", repo.CreateOptions{
		Owner: f.ownerID, Description: `Notes & "quotes" <tags>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(quoted); err != nil {
		t.Fatal(err)
	}
	f.publish("quoted")

	_, body := f.get("/quoted")
	if strings.Contains(body, `content="Notes & "quotes" <tags>"`) {
		t.Fatalf("metadata description was not escaped:\n%s", body)
	}
	for _, want := range []string{"Notes &amp;", "&lt;tags&gt;"} {
		if !strings.Contains(body, want) {
			t.Fatalf("metadata description is missing escaped %q:\n%s", want, body)
		}
	}
}

func TestBuiltInSocialCardIsServed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	resp, err := http.Get(f.http.URL + "/-/static/social-card.png")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("social card = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("social card content type = %q", ct)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) == 0 {
		t.Fatal("social card is empty")
	}
}
