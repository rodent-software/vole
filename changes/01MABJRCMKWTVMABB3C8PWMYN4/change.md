---
title: "Add Markdown syntax help to the shared editor"
state: merged
author: keenan
base: main
head: c64374ae156b650b6de27de4813d3ea05be50f2f
head_ref: 547-markdown-help
closes:
  - 01MABJHSFG7RRMJYF0WR8SFDXC
created: 2026-12-21T05:56:25Z
merged_base: b61d5f33e5e4ae3817d8f5ad34a018e3186783c2
merged_head: 5bfc771332c737db857eb5fd8e76d6e4d26a8ef4
merged_by: keenan
merged_at: 2026-12-21T06:47:01Z
---
The shared Markdown editor already provides preview, formatting tools, and attachment handling. This adds an always-available compact Markdown help panel covering headings, emphasis, code, lists, links, account mentions, and issue/change references.

Verification: go test ./... -count=1; go vet ./...
