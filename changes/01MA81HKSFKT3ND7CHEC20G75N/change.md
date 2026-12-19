---
title: "Adopt the Forge palette for the standard Vole theme"
state: merged
author: keenan
base: main
head: bb81dd904143d27cde9b773fee38859ccccf76b5
head_ref: forge-palette
closes:
  - 01MA81E5EW6M0ME1D6JXS019JX
created: 2026-12-19T20:57:54Z
merged_base: e5faf40438b5573ff72792cc2afce2f8e68a23e3
merged_head: bb81dd904143d27cde9b773fee38859ccccf76b5
merged_by: keenan
merged_at: 2026-12-19T20:58:36Z
---
Replace the cool indigo palette with Forge: warm charcoal surfaces, ember copper accent, dark accent labels, and raised text, status, and syntax tokens. Soft tints are 10% alpha, which keeps every text and syntax token above 4.5:1 on every surface and every composited soft tint (worst audited pair 4.56:1; accent label 7.43:1).

Sync the local docs theme, Mermaid colours, and Pygments stylesheet, update the docs palette note, and extend the contrast regression test to composite every soft tint over every surface and check the docs theme's soft accent.

Verification: CGO_ENABLED=0 go test ./..., CGO_ENABLED=0 go vet ./..., gofmt -l ., mkdocs build --strict, python3 scripts/check-links.py, vale, and git diff --check passed. Local vole workflow run verify still hits the Paca copy-in 'No space left on device' limitation.
