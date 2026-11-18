---
title: "Give channels and releases their own sections"
state: merged
author: keenan
base: main
head: 77d3fde66af0594afabd4860317dbeb95d78558f
head_ref: releases-sections
closes:
  - 01M7QSTRTDSAAH7MW0YC1G1TD3
created: 2026-11-18T17:07:54Z
merged_base: 5baf4e736be8096457f877f5e8b18f73404ed5c5
merged_head: 77d3fde66af0594afabd4860317dbeb95d78558f
merged_by: keenan
merged_at: 2026-11-18T18:02:06Z
---
The releases page presented channels and releases as one undifferentiated
block. This makes them sibling sections:

- **Channels** keeps its heading and explanation, but its table now sits in the
  standard `.panel` instead of a padded card.
- **Releases** gains a heading of its own, so the tag list is no longer read as
  the tail of the channel card.
- The channels empty state becomes the same `.empty-state` region used by other
  lists, with a muted line saying what creating a channel buys.
- The releases empty state keeps the same shape and now separates its headline
  from the muted explanation.
- The release page's Files region uses `.empty-state` too, and no longer repeats
  the "Manage files" action already in the page head.

Verification: `./vole workflow check` and `./vole workflow run verify` pass, as
does the local `go test -tags sqlite_fts5 ./...` run. The new regression test
covers the section order and headings, one empty state per section, and the
Files empty state.
