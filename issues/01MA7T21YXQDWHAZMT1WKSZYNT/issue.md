---
title: "Improve the web design token system"
state: closed
author: keenan
created: 2026-12-19T18:47:04Z
labels:
  - web
assignees:
  - keenan
---
The web stylesheet has solid color and radius tokens, but type sizes, spacing, control heights, motion, and elevation are still scattered as literals across vole.css. Add a reusable token scale, move the core primitives onto it, keep existing theme packs and custom.css overrides compatible, and document the tokens in docs/customization.md.
