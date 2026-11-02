package web

// A name's avatar: a small vole, drawn from the name.
//
// The wordmark is a vole's face, so every account gets one too. The portrait is
// derived from the name and nothing else, which means the same account keeps the
// same face on every page and between visits, and the instance stores no image,
// accepts no upload, and calls no avatar service. Two names that happen to draw
// alike simply share a face: this is decoration, never a credential and never a
// way to tell one account from another.
//
// How it is drawn is the whole of the design:
//
//   - The ground is one of seven colours from the Everforest palette Vole is
//     themed on, pulled toward the page so a row of faces reads at a glance.
//   - The head is the palette's own cream, so the effect is the wordmark's pale
//     vole at small size, and the features use its dark ground colour.
//   - Ears, eyes, whiskers, fur shade and a forehead blaze are the variations.
//     Ears and eyes read at 17px; the whiskers appear at the profile's 52px. It
//     is the same picture at both sizes, not an icon that swaps for a larger one.
//
// Colours live in the stylesheet rather than in the markup, so the palette stays a
// theme decision and the SVG carries only geometry.

import (
	"crypto/sha256"
	"fmt"
	"html/template"
	"strings"
)

// avatarTraits are the face's variable parts. They are derived once from the
// name; every later use of the same name derives the same ones.
//
// Cheek patches and brow strokes were tried and dropped: below 24px they read as
// smudges rather than markings. What is left changes the silhouette (ears), the
// expression (eyes), the fur, and the one marking that survives shrinking, a
// blaze down the forehead.
type avatarTraits struct {
	Ears     int // 0 round, 1 tall
	Eyes     int // 0 open, 1 ringed, 2 closed
	Whiskers int // 0 none, 1 two a side, 2 three a side
	Fur      int // 0 cream, 1 pale, 2 warm
	Blaze    bool
}

// avatarView is one portrait ready to render. Href is empty for a name that is
// not an account; the template then draws a span instead of a link.
type avatarView struct {
	Tone int
	Href string
	SVG  template.HTML
}

// avatar is the portrait for a name, on its own.
func (w *Web) avatar(name string) avatarView { return portrait(name) }

// avatarUser is the portrait for an account, linked to the profile it belongs to
// when the name resolves to one.
func (w *Web) avatarUser(ref userRef) avatarView {
	v := portrait(ref.Name)
	v.Href = ref.Href
	return v
}

// portrait derives the face from the name. SHA-256 rather than a cheap hash
// because its bytes are read as independent traits: with a polynomial hash the
// low bits of two similar names move together, and half a team would share a
// marking. It also means the picture can change only when this code changes,
// never because a store or a rebuild moved.
func portrait(name string) avatarView {
	sum := sha256.Sum256([]byte(name))
	return avatarView{
		Tone: int(sum[8]%7) + 1,
		SVG: buildAvatar(avatarTraits{
			Ears:     int(sum[9] % 2),
			Eyes:     int(sum[10] % 3),
			Whiskers: int(sum[12] % 3),
			Fur:      int(sum[13] % 3),
			Blaze:    sum[14]%2 == 0,
		}),
	}
}

// buildAvatar renders the geometry. Every value is a constant or a trait this
// package chose, never the name, so the markup cannot carry anything a user wrote
// and is safe to hand to the template as HTML.
func buildAvatar(t avatarTraits) template.HTML {
	var b strings.Builder
	b.WriteString(`<svg class="vole-avatar fur-` + fmt.Sprint(t.Fur+1) +
		`" viewBox="0 0 40 40" aria-hidden="true" focusable="false">`)

	// The ears are drawn first and the head over their lower halves, so the two
	// read as one silhouette with bumps rather than as circles floating above a
	// face. A ground-coloured gap between them, the way the wordmark separates
	// them, collapses into noise at 20px.
	earX, earY, earR := 10.2, 10.6, 4.7
	if t.Ears == 1 {
		earX, earY, earR = 10.8, 9.9, 4.0
	}
	for _, side := range []float64{-1, 1} {
		cx := 20 + side*(20-earX)
		fmt.Fprintf(&b, `<circle class="av-fur" cx="%.1f" cy="%.1f" r="%.1f"/>`, cx, earY, earR)
		fmt.Fprintf(&b, `<circle class="av-mark" cx="%.1f" cy="%.1f" r="%.1f"/>`, cx, earY, earR*0.34)
	}
	b.WriteString(`<ellipse class="av-head" cx="20" cy="23.6" rx="12.9" ry="11.5"/>`)

	if t.Blaze {
		// A blaze down the forehead.
		b.WriteString(`<path class="av-mark" d="M20 12.8c1.2 2.1 1.2 4.2 0 6.4-1.2-2.2-1.2-4.3 0-6.4z"/>`)
	}

	switch t.Eyes {
	case 0:
		b.WriteString(`<circle class="av-ink" cx="15.4" cy="21.6" r="2"/>`)
		b.WriteString(`<circle class="av-ink" cx="24.6" cy="21.6" r="2"/>`)
	case 1:
		b.WriteString(`<circle class="av-ring" cx="15.4" cy="21.6" r="2.2"/>`)
		b.WriteString(`<circle class="av-ring" cx="24.6" cy="21.6" r="2.2"/>`)
	default:
		// Closed, content eyes.
		b.WriteString(`<path class="av-line" d="M13.4 21.9c1.2-1.4 2.8-1.4 4 0M22.6 21.9c1.2-1.4 2.8-1.4 4 0"/>`)
	}

	b.WriteString(`<path class="av-nose" d="M18.5 26.6h3l-1.5 1.8z"/>`)
	b.WriteString(`<path class="av-line" d="M20 28.4v1M20 29.4c-.6.8-1.7 1-2.5.4M20 29.4c.6.8 1.7 1 2.5.4"/>`)

	if t.Whiskers > 0 {
		// Two whiskers take the outer pair; three take all of them.
		rows := []int{0, 2}
		if t.Whiskers == 2 {
			rows = []int{0, 1, 2}
		}
		left := [][2]float64{{10.9, 26.4}, {10.5, 27.8}, {10.9, 29.1}}
		for _, i := range rows {
			fmt.Fprintf(&b, `<path class="av-whisker" d="M17.6 %.1fL%.1f %.1f"/>`,
				26.9+float64(i), left[i][0], left[i][1])
			fmt.Fprintf(&b, `<path class="av-whisker" d="M22.4 %.1fL%.1f %.1f"/>`,
				26.9+float64(i), 40-left[i][0], left[i][1])
		}
	}

	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}
