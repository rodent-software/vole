---
author: keenan
created: 2026-11-02T02:36:12Z
reply_to: ""
---
Fixed — that was a real bug, not a palette choice.

`getComputedStyle` serializes a `color-mix()` result as
`color(srgb 0.571765 0.658824 0.461961)`, and the bundle was reading "the first
three numbers" from that string. The digits inside the decimals matched too, so
the sky became `#00b36b600` — not a colour, which the browser paints black — and
every hill was derived from similarly broken input, hence the oversaturation.

The parser now handles both forms a browser can return: `rgb()`/`rgba()` for a
legacy sRGB value, and `color(srgb r g b)` with components in 0..1 for anything
that came through `color-mix()`. Components are clamped because `color()`
components are floats.

Verified in headless Chromium against a real instance, before and after, in both
themes and at both sizes. The fills are now:

- dark-medium: sky `#bba575`, moon `#9da9a0`, hills `#886759` `#596855` `#445a52`
- light-medium: sky `#e7c76e`, sun `#f57d26`, hills `#b6987a` `#889371` `#6f8984`

So the previous commit's palette work was right; only the reading of the resolved
value was wrong. `vole workflow run verify` passes.
