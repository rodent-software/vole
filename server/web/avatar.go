package web

// A name's avatar.
//
// The mark itself is drawn in the browser by DiceBear from a seed, so this file
// decides only the ground and the fallback. Two things follow from that split,
// and both are deliberate:
//
//   - The server renders the account's initial on one of seven Everforest grounds,
//     exactly as every avatar looked before the marks existed. A browser without
//     scripts, or one that has not run the bundle yet, shows a letter rather than
//     an empty tile. The avatar is decoration; nothing about the page depends on
//     it arriving.
//   - The seed is the name, never an index or a session. The same account draws
//     the same mark on every page and between visits, and the instance stores no
//     image, accepts no upload, and calls no avatar service. The bundle is
//     embedded in the binary like every other asset, so choosing an avatar makes
//     no request anywhere.
//
// The tone is derived here rather than in the sheet so a letter keeps its ground
// even when the stylesheet has not loaded; vole.css names the same seven colours.
// The mark is decoration, not an identifier: a name is what identifies an account.

import (
	"crypto/sha256"
	"strings"
)

// avatarView is one avatar ready to render. Href is empty for a name that is not
// an account; the template then draws a span instead of a link.
type avatarView struct {
	// Name is the seed, rendered as an attribute so the browser can draw the mark.
	Name string
	Tone int
	// Initial is the fallback letter, shown until the mark is drawn.
	Initial string
	Href    string
	// Label is set when the avatar is the only content of its element, as in a
	// table cell. It is decoration beside a printed name, but it is the name
	// there, so it has to say so to a screen reader.
	Label string
}

// avatar is the avatar for a name, on its own.
func (w *Web) avatar(name string) avatarView { return portrait(name) }

// avatarUser is the avatar for an account, linked to the profile it belongs to
// when the name resolves to one.
func (w *Web) avatarUser(ref userRef) avatarView {
	v := portrait(ref.Name)
	v.Href = ref.Href
	return v
}

// avatarOnly is avatarUser for a place where the picture is the whole content,
// such as an author cell in a table. It carries the name for a screen reader
// instead of hiding itself the way a decorative avatar does.
func (w *Web) avatarOnly(ref userRef) avatarView {
	v := w.avatarUser(ref)
	v.Label = ref.Name
	return v
}

// portrait derives the ground and the fallback letter from the name. SHA-256
// rather than a cheap hash so two similar names do not land on the same tone by
// construction; the mark's own variation comes from the bundle's seeded PRNG.
func portrait(name string) avatarView {
	sum := sha256.Sum256([]byte(name))
	return avatarView{
		Name:    name,
		Tone:    int(sum[8]%7) + 1,
		Initial: initial(name),
	}
}

// initial is the fallback letter. Account names are authoritative, so the first
// rune is enough; an empty name gets "?" rather than an empty tile.
func initial(name string) string {
	for _, r := range strings.TrimSpace(name) {
		return strings.ToUpper(string(r))
	}
	return "?"
}
