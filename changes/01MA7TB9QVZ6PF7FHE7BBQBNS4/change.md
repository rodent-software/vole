---
title: "Add web design token scales"
state: open
author: keenan
base: main
head: 99d5a27cc4bdd0d647077d24026476fce44fdb5f
head_ref: improve-web-design-tokens
closes:
  - 01MA7T21YXQDWHAZMT1WKSZYNT
created: 2026-12-19T18:52:07Z
---
The stylesheet had colour and radius tokens, but type sizes, spacing, control heights, motion, and elevation were still literals spread through vole.css. This adds scales for shape, spacing, controls, type, motion, and elevation, moves the core layout and controls onto them, and documents the new tokens for instance themes and custom.css. --radius and --radius-lg remain aliases for the shape scale, so existing overrides still work.

A second commit adds interaction tokens and states: a shared focus-ring colour, disabled/readonly form treatments, selection and placeholder colours, global accent-color, a consistent hover for plain <button class="secondary">, and scoped repository-description rules so the header and landing cards no longer override each other. Focus rings now cover summary and tabindex controls too.

A new test in server/web/css_test.go checks that every var() in vole.css is defined, every token is used, and no literal font size bypasses --font-scale. server/ui_test.go now checks the token-backed text scaling.

Verification: CGO_ENABLED=0 go test ./..., CGO_ENABLED=0 go vet ./..., gofmt -l ., python3 scripts/check-links.py, vale ., and vole workflow check passed. vole workflow run verify could not run: Paca's copy-in failed with 'No space left on device' before the workflow started.
