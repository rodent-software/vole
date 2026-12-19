---
title: "Fix standard theme contrast failures"
state: merged
author: keenan
base: main
head: e5faf40438b5573ff72792cc2afce2f8e68a23e3
head_ref: contrast-pass
closes:
  - 01MA801289CT18NG1Z1QNT1CAK
created: 2026-12-19T20:35:33Z
merged_base: e76265f8ac02073fc3decf1ac5325d677b91f855
merged_head: e5faf40438b5573ff72792cc2afce2f8e68a23e3
merged_by: keenan
merged_at: 2026-12-19T20:40:30Z
---
Raise the muted and faint text tokens and the syntax comment colour so normal-size text clears 4.5:1 on every theme surface. Use the dark ground colour for --accent-fg so labels on filled accent controls pass instead of white on indigo. The chosen values keep the neutral/indigo hierarchy: muted 7.40:1 and faint 5.85:1 on panels, comment 5.70:1 on panels, accent foreground 6.13:1 on accent.

Regenerate the Pygments stylesheet, update the Mermaid line colour and docs-theme tokens, document the contrast baseline in docs/customization.md, and add a Go contrast regression test for the standard palette plus a check that docs-theme stays in step with vole.css.

Verification: CGO_ENABLED=0 go test ./..., CGO_ENABLED=0 go vet ./..., gofmt -l ., mkdocs build --strict, python3 scripts/check-links.py, vale, and git diff --check passed. vole workflow run verify cannot run locally because Paca copy-in fails with 'No space left on device'.
