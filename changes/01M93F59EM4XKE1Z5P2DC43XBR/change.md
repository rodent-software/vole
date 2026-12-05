---
title: "Name Paca as the macOS executor, not Tart"
state: merged
author: keenan
base: main
head: 8bb779043aa52ebee46ed1a055dfe278ffe2bb03
head_ref: docs/paca-direction
created: 2026-12-05T16:03:57Z
merged_base: 01d607d538e970b60b8139ec9253df75a54d4fe4
merged_head: fa74a1327279b918d365876b2a9397c651fa9e32
merged_by: keenan
merged_at: 2026-12-05T16:45:12Z
---
Two comments and one docs section still described the guest backend as Tart. The
macOS backend is Paca, and Tart is not an option at all: it moved to
`openai/tart` under FSL-1.1-ALv2, whose Permitted Purpose excludes a product that
offers substantially similar functionality, which a forge with a macOS runner is.

- `ci/execute`: the second-backend example and the `Backend` value now name Paca.
- `docs/runner.md`: Paca is the first guest backend, with the Windows and
  microVM work still on the same seam; the remaining gaps point at #434.

No behaviour change; comments and docs only. `vole workflow check` passes.
