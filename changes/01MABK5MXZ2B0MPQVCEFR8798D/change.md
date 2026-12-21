---
title: "Expand the command palette to repositories, accounts, and releases"
state: open
author: keenan
base: main
head: 4394ed185a69379d8348027bea46ba278c20e2b4
head_ref: 553-palette-results
closes:
  - 01MABJJY2ADG5CD4G7QB5NKAAF
created: 2026-12-21T06:03:40Z
---
The command palette now returns visible repositories, accounts, and release tags alongside issues, changes, and comments. Results are grouped by kind with clear labels, preserve keyboard navigation through the existing row links, and keep private repository results hidden from readers who cannot open them.

Verification: go test ./... -count=1; go vet ./...
