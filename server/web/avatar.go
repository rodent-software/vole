package web

// A name's avatar: an abstract mark derived from the name.
//
// A forge's avatars do not need to look like anything. What they need is to be
// stable, quiet, and different from the next person's at 17px. So each account
// gets a single curled stroke — a burrow turned in on itself, or a fern frond, or
// a shell; whichever you see is up to you, and the picture never names it. The
// whole of Vole's vocabulary is here: one cream line on an earthy ground, the
// same stroke width and round caps everywhere, and nothing literal.
//
// Everything is derived from the name and nothing else. The same account keeps
// the same mark on every page and between visits, and the instance stores no
// image, accepts no upload, and calls no avatar service. Two names that happen to
// draw alike simply share a mark: this is decoration, never a credential and
// never a way to tell one account from another.
//
// How it is drawn:
//
//   - The ground is one of seven colours from the Everforest palette Vole is
//     themed on, pulled toward the page so a row of marks reads at a glance.
//   - The stroke is the palette's own cream. There is only one mark, so it can
//     afford the contrast.
//   - How far the curl winds (a hook up to two turns), its tightness, direction,
//     rotation, thickness and position are the variations.
//
// Colours live in the stylesheet rather than in the markup, so the palette stays a
// theme decision and the SVG carries only geometry. The name is never
// interpolated into the markup; a test holds that.

import (
	"crypto/sha256"
	"fmt"
	"html/template"
	"math"
	"strings"
)

// avatarSegments is how many points the curl is drawn with. At 40 units for a
// 17px avatar, a segment spans at most about a tenth of a pixel of curve, which
// is below what a screen can show; more points only make the markup larger.
const avatarSegments = 32

// avatarTraits are the mark's variable parts. Every field is an index into a
// small range, so a name maps to them without any other input.
type avatarTraits struct {
	Turns     int // 0..3, a hook up to two turns
	Inner     int // 0..2, where the curl starts from the centre
	Outer     int // 0..5, how far out it unwinds
	Rotation  int // 0..7, in 45-degree steps
	Direction int // 0 clockwise, 1 anticlockwise
	Width     int // 0..2, stroke thickness
	OffsetX   int // -3..3, tenths of a unit from the centre
	OffsetY   int // -3..3
}

// avatarView is one portrait ready to render. Href is empty for a name that is
// not an account; the template then draws a span instead of a link.
type avatarView struct {
	Tone int
	Href string
	SVG  template.HTML
}

// avatar is the mark for a name, on its own.
func (w *Web) avatar(name string) avatarView { return portrait(name) }

// avatarUser is the mark for an account, linked to the profile it belongs to when
// the name resolves to one.
func (w *Web) avatarUser(ref userRef) avatarView {
	v := portrait(ref.Name)
	v.Href = ref.Href
	return v
}

// portrait derives the mark from the name. SHA-256 rather than a cheap hash
// because its bytes are read as independent traits: with a polynomial hash the
// low bits of two similar names move together, and half a team would draw the
// same curl. It also means the picture can change only when this code changes,
// never because a store or a rebuild moved.
func portrait(name string) avatarView {
	sum := sha256.Sum256([]byte(name))
	return avatarView{
		Tone: int(sum[8]%7) + 1,
		SVG: buildAvatar(avatarTraits{
			Turns:     int(sum[9] % 4),
			Inner:     int(sum[10] % 3),
			Outer:     int(sum[11] % 6),
			Rotation:  int(sum[12] % 8),
			Direction: int(sum[13] % 2),
			Width:     int(sum[14] % 3),
			OffsetX:   int(sum[15]%7) - 3,
			OffsetY:   int(sum[16]%7) - 3,
		}),
	}
}

// buildAvatar renders the stroke. Every value is a number this package chose,
// never the name, so the markup cannot carry anything a user wrote and is safe to
// hand to the template as HTML.
func buildAvatar(t avatarTraits) template.HTML {
	turns := 0.85 + float64(t.Turns)*0.42
	inner := 1.0 + float64(t.Inner)*0.5
	outer := 8.5 + float64(t.Outer)*1.2
	rotate := float64(t.Rotation) * math.Pi / 4
	direction := 1.0
	if t.Direction == 1 {
		direction = -1
	}
	width := 2.2 + float64(t.Width)*0.6
	cx := 20 + float64(t.OffsetX)*0.7
	cy := 20 + float64(t.OffsetY)*0.7

	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="vole-avatar" viewBox="0 0 40 40" aria-hidden="true" focusable="false">`)
	fmt.Fprintf(&b, `<path class="av-mark" fill="none" stroke-width="%.1f" d="`, width)
	for i := 0; i <= avatarSegments; i++ {
		f := float64(i) / avatarSegments
		angle := rotate + direction*f*turns*2*math.Pi
		radius := inner + (outer-inner)*f
		x := cx + math.Cos(angle)*radius
		y := cy + math.Sin(angle)*radius
		if i == 0 {
			fmt.Fprintf(&b, "M%.1f %.1f", x, y)
			continue
		}
		fmt.Fprintf(&b, "L%.1f %.1f", x, y)
	}
	b.WriteString(`"/></svg>`)
	return template.HTML(b.String())
}
