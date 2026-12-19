---
title: "Replace the theme system with one standard Vole theme"
state: merged
author: keenan
base: main
head: 56a5cdc3f8e14ca047caf5390643bd4b3d410983
head_ref: standard-vole-theme
closes:
  - 01MA7VYQ28BSY4A12VXN2QCZGS
created: 2026-12-19T19:23:06Z
merged_base: 247079febaeb63fb15566d58365b7896c7e9a55a
merged_head: d557aa023b895c3933f12fde273f92d392f8d9de
merged_by: keenan
merged_at: 2026-12-19T20:25:42Z
---
Replaces the multi-theme system with one fixed standard Vole theme using the existing neutral/indigo tokens. Removes Everforest and the third-party palettes, the account theme picker, and selectable profile/themes instance packs. Keeps profile/custom.css as the single instance override path and keeps the browser text-size preference.

Syntax highlighting now uses the standard theme's --syn-* tokens. The removed palette CSS and license files are dropped from NOTICE, appearance.js handles only font scaling, and docs/tests cover the single-theme contract. The docs site keeps its own local dark palette for now and its comments no longer point at the deleted forge stylesheet.

This request is stacked on #500 (base improve-web-design-tokens) and should be retargeted to main once #500 lands.

Verification: CGO_ENABLED=0 go test ./..., CGO_ENABLED=0 go vet ./..., gofmt -l ., python3 scripts/check-links.py, vale ., vole workflow check, and mkdocs build --strict passed.
