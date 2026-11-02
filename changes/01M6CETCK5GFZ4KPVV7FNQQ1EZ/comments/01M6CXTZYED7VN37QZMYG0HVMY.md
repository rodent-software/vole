---
author: keenan
created: 2026-11-02T01:26:32Z
reply_to: ""
---
Added a second commit to this change: **every name now draws a vole portrait**.

The wordmark is already a vole's face, so the avatar is that idea at name scale.
It replaces the initials everywhere the old avatar appeared — profiles, the
directory, comment cards, inline review notes, approvals, and the contributor
list — through one `avatar` partial, so there is a single picture of a name on
every surface.

How it is built:

- **Derived, never stored.** `server/web/avatar.go` hashes the account name with
  SHA-256 and reads the bytes as independent traits: ear shape, eyes (open,
  ringed, closed), whiskers, fur shade, a forehead blaze, and one of seven
  grounds. The same name draws the same face on every page and between visits;
  the instance keeps no image, accepts no upload, and calls no avatar service.
- **Theme, not decoration added on top.** The seven grounds are the Everforest
  accents pulled toward the page; the fur and features are the palette's own
  cream and dark ground. The tones are deliberately identical in every
  Everforest variant, so a person does not change colour with the theme.
- **Inline SVG with the palette in the stylesheet.** No images, no fonts, no
  requests, no CSP change; the SVG carries geometry and the sheet carries
  colour.
- **Two sizes, one picture.** It reads at 17px in an inline review note and at
  52px on the profile. Two shapes were dropped because they failed at the small
  size: a ground-coloured gap to separate the ears (the wordmark's trick — it
  becomes noise) and cheek/brow markings (they become smudges). Ears and head
  are one silhouette instead, and the blaze is the only marking left.

The portrait is decoration: every call site prints the account name beside it,
so the picture is `aria-hidden` and a linked avatar is `tabindex="-1"`. The name
is never interpolated into the markup — the builder takes only integer traits —
and a test holds that a hostile name cannot reach the SVG.

Verification: `vole workflow run verify` passes again. New tests cover
determinism, variation across names, tone range, well-formed XML, the
no-user-text invariant, link-or-no-link by roster membership, and that the
profile renders the portrait.
