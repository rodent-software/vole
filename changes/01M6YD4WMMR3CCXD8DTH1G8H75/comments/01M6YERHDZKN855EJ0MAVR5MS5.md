---
author: keenan
created: 2026-11-08T20:49:23Z
reply_to: ""
---
Changed the light-theme brand mark again, per review:

- No dark tile. The head stays the page/light colour.
- A dark outline is drawn with four offset `drop-shadow`s around the masked shape.
- Tokens are now `--mark-fill` and `--mark-outline`; dark themes keep the transparent emblem, and light themes opt into the light fill + dark outline.
- The mark stays 30px.

Head moved to `e3b9c83`; `./vole workflow run verify` passes.
