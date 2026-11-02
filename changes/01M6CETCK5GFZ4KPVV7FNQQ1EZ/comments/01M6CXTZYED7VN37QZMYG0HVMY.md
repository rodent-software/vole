---
author: keenan
created: 2026-11-02T01:26:32Z
reply_to: ""
---
Switched the avatars to **landscapes**.

One thing to know first: **DiceBear has no landscape style.** Its collection is
people, robots and abstract marks. So the bundle now carries a Landscape style
written against DiceBear's core API: the seeded PRNG, the option handling, the
100×100 box and the circular mask are still DiceBear's (MIT), and the style is
part of Vole under this project's licence. The Shapes licence file is gone with
Shapes.

The art is one idea:

- **The sky is the account's ground** — the same seven Everforest tones as before,
  read from the element, so the fallback initial and the finished landscape share
  a sky.
- **Two or three hills**, each the sky a step darker, drawn as circles whose
  centres sit below the box so only the ridge shows. Back to front with one step
  of shade between them is what gives depth at 17px without an outline.
- **A sun** from Everforest's cream, yellow or sunset orange, placed above the
  highest ridge so it is never lost; a low ridge can swallow its foot like a
  sunset.

The bundle is now **10KB (4KB gzipped)** and an avatar is ~470 bytes of SVG,
down from 18KB and ~800 because Shapes was the bigger style. Everything else
holds: no stored image, no upload, no request to an avatar service, the initial
on the tone as the no-script fallback, and a unique clip-mask id per mark.

`vole workflow run verify` passes, including the licence inventory (one DiceBear
licence file now, since the style is ours). I previewed the bundle's actual
output at 20px and 52px on both themes before pushing; at 20px it reads as a sun
and a horizon, and the seven skies keep people distinguishable in a list.
