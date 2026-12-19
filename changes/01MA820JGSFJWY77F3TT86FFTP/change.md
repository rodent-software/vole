---
title: "Add the forged workbench material pass"
state: merged
author: keenan
base: main
head: 5fe12877378e54de97ec818f51c1c9e7db079630
head_ref: forged-workbench
closes:
  - 01MA81SVQE5R6KZFHT2TXT6MC0
created: 2026-12-19T21:06:04Z
merged_base: bb81dd904143d27cde9b773fee38859ccccf76b5
merged_head: 5fe12877378e54de97ec818f51c1c9e7db079630
merged_by: keenan
merged_at: 2026-12-19T21:11:02Z
---
Give the Forge palette tactile depth without literal textures: machined bevels on panels and stamped labels, recessed inputs and code wells, pressed primary and secondary controls, indicator-lamp status dots, hard offset shadows on popovers and dialogs, and a solid top rail with a plaqued brand mark. Reduce the shape scale so controls and tags read as machined plates rather than pills.

Mirror the same material grammar in docs-theme, keeping tables, diffs, and logs flat where density matters, and document the new material tokens in docs/customization.md. The contrast test still passes with all text/syntax tokens above 4.5:1 on surfaces and soft tints.

Verification: CGO_ENABLED=0 go test ./..., CGO_ENABLED=0 go vet ./..., gofmt -l ., mkdocs build --strict, python3 scripts/check-links.py, vale, and git diff --check passed. Local vole workflow run verify still hits the Paca copy-in 'No space left on device' limitation.
