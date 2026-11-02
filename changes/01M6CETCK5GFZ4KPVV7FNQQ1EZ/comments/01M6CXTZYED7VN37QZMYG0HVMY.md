---
author: keenan
created: 2026-11-02T01:26:32Z
reply_to: ""
---
Reworked the avatars: the vole faces were too literal, so a name now gets **one
abstract curled stroke** instead — a burrow turned in on itself, a fern frond, a
shell, whichever you see. The picture never says which.

- **One line, one palette.** A cream stroke with round caps on one of seven
  earthy grounds, identical stroke language everywhere. It reads at 17px in an
  inline review note and still looks deliberate at the profile's 52px.
- **Quiet, not illustrated.** The variation is how far the curl winds (a hook up
  to two turns), its tightness, direction, rotation, thickness and position, plus
  the ground colour. Nothing in it depicts anything.
- **Same derivation.** SHA-256 over the account name, nothing stored, no upload,
  no avatar service. The markup is one `<path fill="none">`; the stylesheet owns
  the stroke colour and the seven grounds, so the palette stays a theme decision.

I drew a few systems before settling on this one. A crescent was elegant but
nearly identical between names; concentric arches read as rainbows or smiles;
rings, mosaics, pebble clusters and tally marks read as icons. The curl was the
only one that stayed abstract, stayed legible at 17px, and carried enough
variation to tell people apart.

`vole workflow run verify` passes. The avatar tests now also pin that the mark is
one stroke: a single path, no second shape.
