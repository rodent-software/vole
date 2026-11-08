---
author: keenan
created: 2026-11-08T20:44:59Z
reply_to: ""
---
Changed the brand mark for light themes.

It was the theme's ink as a transparent mask, which looked smudgy on a pale bar. It is now a rounded tile in `--fg` with the page colour showing through the head, matching the favicon's figure-ground. Dark themes keep the old transparent emblem.

The treatment is token-driven (`--mark-tile`, `--mark-ink`, `--mark-pad`), so a custom light theme can opt in from its own stylesheet. The mark is also 30px instead of 28px.

Head moved to `8911ab5`; `./vole workflow run verify` passes.
