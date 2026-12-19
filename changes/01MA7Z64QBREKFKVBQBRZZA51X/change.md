---
title: "Port the docs theme to the standard Vole theme"
state: open
author: keenan
base: standard-vole-theme
head: 7c15368c94591f0088449b3bd19230553bc8c790
head_ref: port-docs-theme
closes:
  - 01MA7Z3A3JE7K2RY38GFAFZC5V
created: 2026-12-19T20:16:41Z
---
Port the local docs-theme palette to the standard Vole theme tokens. Regenerate docs-theme/assets/pygments.css from the standard --syn-* colours, update the Mermaid theme variables, and keep the documentation theme notes in step with the forge stylesheet.

Docs and the forge now share one dark visual language: neutral surfaces, indigo accent, and the same status/syntax colours. The docs site remains dark-only.

Verification: mkdocs build --strict, scripts/gen-pygments-css.py, CGO_ENABLED=0 go test ./..., scripts/check-links.py, vale ., vole workflow check, and git diff --check passed.

This request is stacked on #502 (base standard-vole-theme) and should be retargeted into the stack once #502 lands.
