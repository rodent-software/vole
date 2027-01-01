---
title: "Show more review comment context by default"
state: closed
author: keenan
created: 2027-01-01T17:59:03Z
labels:
  - web
assignees:
  - keenan
---
The recent inline review UX pass over-collapsed threads: current resolved findings, replies, and code snippets were hidden behind disclosures, making the conversation hard to scan.

Bring the important context back by default:
- Render current-head review cards and findings as sections rather than disclosures; keep older/superseded reviews collapsed with a useful body excerpt.
- Show thread replies directly in conversation; on the Files diff show up to two replies in full, and for longer threads keep the latest reply visible while folding the earlier ones.
- Replace folded code snippets with a compact three-line inline excerpt (anchor plus nearby context), keeping only the extra context behind a disclosure.
