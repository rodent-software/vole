---
title: "Expand the command palette to repositories, accounts, and releases"
state: merged
author: keenan
base: main
head: 4394ed185a69379d8348027bea46ba278c20e2b4
head_ref: 553-palette-results
closes:
  - 01MABJJY2ADG5CD4G7QB5NKAAF
created: 2026-12-21T06:03:40Z
merged_base: bc27c2569bd72ff2adb2e32f91c78d225dbf3903
merged_head: 3f47ed86aa74c9c06d12118f5567adebf800b63f
merged_by: keenan
merged_at: 2026-12-21T06:48:25Z
---
The command palette now returns visible repositories, accounts, and release tags alongside issues, changes, and comments. Results are grouped by kind with clear labels, preserve keyboard navigation through the existing row links, and keep private repository results hidden from readers who cannot open them.

Verification: go test ./... -count=1; go vet ./...
