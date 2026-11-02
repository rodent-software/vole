package web

// The server renders the ground and the fallback letter; the mark itself is drawn
// in the browser by the embedded DiceBear bundle. These tests hold the server's
// half of that contract: a stable ground, a stable letter, the name as the seed,
// a profile link only for real accounts, and the assets the browser needs.

import (
	"bytes"
	"strings"
	"testing"
)

func TestAvatarIsStableForAName(t *testing.T) {
	t.Parallel()
	first := portrait("alice")
	for i := 0; i < 5; i++ {
		again := portrait("alice")
		if again.Tone != first.Tone || again.Initial != first.Initial {
			t.Fatalf("avatar for alice changed between calls: %+v then %+v", first, again)
		}
	}
	if first.Initial != "A" {
		t.Fatalf("initial = %q, want A", first.Initial)
	}
	if portrait("").Initial != "?" {
		t.Fatalf("empty name initial = %q, want ?", portrait("").Initial)
	}
	if portrait("alice").Tone == portrait("bob").Tone && portrait("alice").Tone == portrait("adam").Tone {
		t.Fatal("three names share one ground, so the tone is not deriving from the name")
	}
}

func TestAvatarToneIsInRange(t *testing.T) {
	t.Parallel()
	seen := map[int]bool{}
	for i := 0; i < 200; i++ {
		name := "account-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		tone := portrait(name).Tone
		if tone < 1 || tone > 7 {
			t.Fatalf("portrait(%q).Tone = %d, want 1..7", name, tone)
		}
		seen[tone] = true
	}
	if len(seen) < 6 {
		t.Fatalf("only %d of 7 grounds appeared across 200 names", len(seen))
	}
}

// The seed is the name and it reaches the page as an attribute, so the escaping
// the template does is all that stands between a hostile name and the DOM. A Git
// author is a string somebody typed, so this is a real input and not a
// hypothetical one.
func TestAvatarMarkupEscapesTheName(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	hostile := `"><script>alert(1)</script>`
	var out bytes.Buffer
	if err := s.web.Tmpl.ExecuteTemplate(&out, "avatar", s.web.avatar(hostile)); err != nil {
		t.Fatal(err)
	}
	markup := out.String()
	if strings.Contains(markup, "<script") {
		t.Fatalf("a hostile name escaped the attribute:\n%s", markup)
	}
	if !strings.Contains(markup, "data-avatar=") {
		t.Fatalf("the avatar lost its seed:\n%s", markup)
	}
}

func TestAvatarLinkedOnlyWhenTheNameIsAnAccount(t *testing.T) {
	t.Parallel()
	s := newSite(t)

	plain := s.web.avatar("alice")
	if plain.Href != "" || plain.Name != "alice" {
		t.Fatalf("a bare avatar = %+v", plain)
	}
	linked := s.web.avatarUser(s.web.userRef("alice"))
	if linked.Href != "/u/alice" || linked.Name != "alice" {
		t.Fatalf("linked avatar = %+v", linked)
	}
	// A name that is not an account still gets an avatar, but no link to a 404.
	stranger := s.web.avatarUser(s.web.userRef("nobody"))
	if stranger.Href != "" || stranger.Name != "nobody" {
		t.Fatalf("unknown account avatar = %+v", stranger)
	}
}

func TestAvatarRendersInTheChrome(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	body := s.serve(t, nil, "/u/alice").Body.String()

	// The server's half: a ground, the letter, and the name for the browser.
	if !strings.Contains(body, `data-avatar="alice"`) {
		t.Fatalf("the profile does not carry the avatar seed:\n%s", body)
	}
	if !strings.Contains(body, `>A</span>`) && !strings.Contains(body, `>A</a>`) {
		t.Fatalf("the profile has no fallback letter:\n%s", body)
	}
	// No server-rendered SVG any more: the mark is the browser's job.
	if strings.Contains(body, `class="vole-avatar"`) {
		t.Fatalf("the server is still drawing a mark:\n%s", body)
	}
	// The page loads the bundle, and the avatar is decoration beside the name.
	if !strings.Contains(body, `/static/dicebear-avatars.min.js`) {
		t.Fatalf("the profile does not load the avatar bundle:\n%s", body)
	}
	if !strings.Contains(body, `data-avatar="alice" aria-hidden="true"`) {
		t.Fatalf("the avatar is not hidden from assistive technology:\n%s", body)
	}
}

// The bundle and its licences are embedded like every other asset, because the
// binary has to be the whole program and the licence inventory in NOTICE has to
// match what ships.
func TestAvatarAssetsAreEmbedded(t *testing.T) {
	t.Parallel()
	bundle, err := staticFS.ReadFile("static/dicebear-avatars.min.js")
	if err != nil {
		t.Fatalf("the avatar bundle is not embedded: %v", err)
	}
	if len(bundle) < 4_000 {
		t.Fatalf("the avatar bundle is %d bytes, which cannot be DiceBear", len(bundle))
	}
	for _, want := range []string{"VoleAvatars", "DiceBear", "Landscape"} {
		if !strings.Contains(string(bundle), want) {
			t.Fatalf("the avatar bundle does not mention %q", want)
		}
	}

	core, err := staticFS.ReadFile("static/dicebear.LICENSE")
	if err != nil {
		t.Fatalf("the DiceBear licence is not embedded: %v", err)
	}
	if !strings.Contains(string(core), "MIT License") {
		t.Fatalf("dicebear.LICENSE does not read as MIT:\n%s", core)
	}
}

// In an author or assignee cell the avatar is the whole content, so it stops
// being decoration: it must not hide from assistive technology, and it needs the
// name it stands for.
func TestAvatarOnlyCarriesTheName(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	view := s.web.avatarOnly(s.web.userRef("alice"))
	if view.Label != "alice" || view.Href != "/u/alice" {
		t.Fatalf("avatarOnly = %+v", view)
	}
	var out bytes.Buffer
	if err := s.web.Tmpl.ExecuteTemplate(&out, "avatar", view); err != nil {
		t.Fatal(err)
	}
	markup := out.String()
	if strings.Contains(markup, `aria-hidden`) || strings.Contains(markup, `tabindex="-1"`) {
		t.Fatalf("an image-only avatar is hidden from assistive technology:\n%s", markup)
	}
	if !strings.Contains(markup, `aria-label="alice"`) {
		t.Fatalf("the image-only avatar has no accessible name:\n%s", markup)
	}

	// A name that is not an account still needs a name, but no link.
	stranger := s.web.avatarOnly(s.web.userRef("nobody"))
	out.Reset()
	if err := s.web.Tmpl.ExecuteTemplate(&out, "avatar", stranger); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `role="img" aria-label="nobody"`) {
		t.Fatalf("an unknown name lost its label:\n%s", out.String())
	}
}
