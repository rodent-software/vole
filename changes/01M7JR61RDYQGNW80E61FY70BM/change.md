---
title: "Manage release channels from the releases page"
state: merged
author: keenan
base: main
head: de72893e35f2fe73bb1741b88dcbabdfb238c8b0
head_ref: web-release-channels
created: 2026-11-16T17:58:51Z
merged_base: 529a84575560f6353790232716933a07b1edb821
merged_head: de72893e35f2fe73bb1741b88dcbabdfb238c8b0
merged_by: keenan
merged_at: 2026-11-16T18:05:39Z
---
Replace the separate channel listing page with a channel card on Releases. The card lists each channel with its target, description, and dangling state, and puts the channel name on its target tag row.

Maintainers can now create, move, and clear channels from that card. The form takes the same name, annotated-tag, and description checks as `vole release channel set`, and writes a fail-closed audit record (`web.channel.set` / `web.channel.clear`).

The channel redirect and file routes are unchanged; only the listing route is removed.

Verification: `./vole workflow check` and `./vole workflow run verify` (format, vet, build, licenses, govulncheck, packages, deployment files, Markdown links, CLI reference, docs, race tests).
