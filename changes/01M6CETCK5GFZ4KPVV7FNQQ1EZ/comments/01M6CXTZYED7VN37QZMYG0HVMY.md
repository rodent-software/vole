---
author: keenan
created: 2026-11-02T01:26:32Z
reply_to: ""
---
Third take on the avatars, and this one actually uses DiceBear.

**What ships:** DiceBear's Shapes style, with the Everforest palette. The bundle
is `@dicebear/core` 9.3.1 + `@dicebear/shapes` 9.4.2, built with esbuild and
committed as `server/web/static/dicebear-avatars.min.js` (18KB, 5.5KB gzipped),
the same way htmx, Prism and canvas-confetti are vendored. Source for the bundle
is `scripts/avatars-entry.js`.

**Why it is drawn in the browser:** DiceBear is a JavaScript library and Vole is
a Go binary with no JavaScript runtime, so there are only two honest options —
run JS in the page, or reimplement the library in Go. This takes the first. The
server renders the account's initial on its ground, and the bundle replaces it
with the mark once the page runs. A browser without scripts keeps the initial, so
nothing on the page depends on the bundle; the seed is the account name, so the
same person draws the same mark everywhere; and the ground is read from the
element, so `vole.css` stays the only palette.

**What it costs:** one script on every page (5.5KB gzipped), and avatars that are
decoration rather than server HTML. No request ever leaves the instance, nothing
is stored, and no upload is accepted.

**Licences:** MIT for the library, CC0 1.0 for the Shapes design. The licence
files sit beside the bundle, `NOTICE` inventories them, and
`vole workflow run verify` (including the licence check) passes.

Two details in the wrapper: each mark gets a unique clip-mask id, because SVG ids
are document-wide and a directory page holds fifty of them; and DiceBear's
embedded RDF metadata block is stripped, since it is identical for every avatar
and its licence is already in `NOTICE`.

The hand-drawn marks from the previous commits are gone. If a different DiceBear
style is wanted later, it is one more package in the bundle plus a rebuild.
