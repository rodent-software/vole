---
author: keenan
created: 2026-11-02T02:02:15Z
reply_to: ""
---
Two refinements on top of the landscapes:

- **Rounded squares instead of circles.** The element's `border-radius: 30%` does
  the clip, so DiceBear's circular mask and the per-mark id it carried are gone —
  each avatar is ~130 bytes smaller and a mark no longer has a document-wide id.
- **The disc follows the theme.** On a dark theme it is the moon: pale cream,
  near-white and a cool grey. On a light theme it stays the sun: cream, yellow and
  sunset orange. Switching theme in the account page redraws the avatars in place —
  the bundle watches `data-theme` on `<html>`, which theme.js sets, so following
  the operating system goes through the same path.

Rendered the bundle's real output at 20px and 52px on both themes with the rounded
clip applied before pushing. `vole workflow run verify` passes.
