package web

// The portrait is a deterministic function of the name, and the markup is built
// from geometry rather than from the name. These tests hold both: the same name
// draws the same face, different names draw different faces, and a name cannot
// put anything into the SVG.

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

func wellFormed(t *testing.T, markup string) {
	t.Helper()
	decoder := xml.NewDecoder(strings.NewReader(markup))
	for {
		_, err := decoder.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("avatar is not well-formed XML: %v\n%s", err, markup)
		}
	}
}

func TestAvatarIsStableForAName(t *testing.T) {
	t.Parallel()
	first := portrait("alice")
	for i := 0; i < 5; i++ {
		again := portrait("alice")
		if again.Tone != first.Tone || again.SVG != first.SVG {
			t.Fatalf("portrait of alice changed between calls:\n%s\n%s", first.SVG, again.SVG)
		}
	}
	if portrait("alice").Tone != portrait("alice").Tone {
		t.Fatal("tone is not deterministic")
	}
	// A name is not case-folded into another account's face by accident: the
	// canonical account name is what the caller passes, and that is what varies.
	if portrait("alice").SVG == portrait("bob").SVG && portrait("alice").Tone == portrait("bob").Tone {
		t.Fatal("two names drew the same portrait")
	}
}

func TestAvatarVariesAcrossNames(t *testing.T) {
	t.Parallel()
	tones := map[int]bool{}
	faces := map[string]bool{}
	for _, name := range []string{
		"alice", "bob", "adam", "keenan", "wilbur", "coding-agent", "reviewer",
		"a", "z", "aa", "ab", "ba", "someone-with-a-long-name", "x1", "x2",
		"moss", "bark", "clay", "river", "heather", "straw", "stone",
	} {
		v := portrait(name)
		tones[v.Tone] = true
		faces[string(v.SVG)] = true
		wellFormed(t, string(v.SVG))
	}
	if len(tones) < 5 {
		t.Fatalf("only %d of 7 tones appeared: %v", len(tones), tones)
	}
	if len(faces) < 15 {
		t.Fatalf("only %d distinct faces across 22 names", len(faces))
	}
}

func TestAvatarToneIsInRange(t *testing.T) {
	t.Parallel()
	for i := 0; i < 200; i++ {
		name := "account-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		if tone := portrait(name).Tone; tone < 1 || tone > 7 {
			t.Fatalf("portrait(%q).Tone = %d, want 1..7", name, tone)
		}
	}
}

// The name is never interpolated into the markup, so the one place a page hands
// the template raw HTML cannot carry user text. This is the test that keeps it
// that way: if a future change prints the name into a title or a data attribute,
// it fails here.
func TestAvatarMarkupCannotCarryTheName(t *testing.T) {
	t.Parallel()
	hostile := `</svg><script>alert(1)</script>`
	v := portrait(hostile)
	markup := string(v.SVG)
	if strings.Contains(markup, "<script") || strings.Contains(markup, "alert") {
		t.Fatalf("the name reached the markup:\n%s", markup)
	}
	if strings.Contains(markup, "svg><svg") {
		t.Fatalf("the name closed the element:\n%s", markup)
	}
	wellFormed(t, markup)
}

func TestAvatarLinkedOnlyWhenTheNameIsAnAccount(t *testing.T) {
	t.Parallel()
	s := newSite(t)

	plain := s.web.avatar("alice")
	if plain.Href != "" {
		t.Fatalf("a bare portrait has an href: %+v", plain)
	}
	linked := s.web.avatarUser(s.web.userRef("alice"))
	if linked.Href != "/u/alice" {
		t.Fatalf("linked portrait href = %q", linked.Href)
	}
	// A name that is not an account still gets a face, but no link to a 404.
	stranger := s.web.avatarUser(s.web.userRef("nobody"))
	if stranger.Href != "" || stranger.SVG == "" {
		t.Fatalf("unknown account portrait = %+v", stranger)
	}
}

func TestAvatarRendersInTheChrome(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	body := s.serve(t, nil, "/u/alice").Body.String()
	if !strings.Contains(body, `<svg class="vole-avatar`) {
		t.Fatalf("the profile does not render a portrait:\n%s", body)
	}
	// The portrait is decoration: the account name is beside it, so it is hidden
	// from assistive technology and skipped by Tab.
	if !strings.Contains(body, `aria-hidden="true"`) {
		t.Fatalf("the profile portrait is not hidden from assistive technology:\n%s", body)
	}
	if strings.Contains(body, `class="avatar c7"`) && !strings.Contains(body, "<svg") {
		t.Fatalf("an avatar rendered without its portrait:\n%s", body)
	}
}
