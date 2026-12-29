---
title: "Enable finding-based review conversation with lemming"
state: open
author: keenan
base: main
head: e1b4aa39d35b5fb79ee00c6bcb5ccf68e097ce94
head_ref: ci/lemming-review-conversation
created: 2026-12-29T17:30:42Z
---
Enable the review/fix conversation loop with lemming.

- Pin agent and reviewer workflows to `lemming@ccf1db9673f5a0f469b8556bcba62ef451546f80` (thread-aware workers and Vole CLI image).
- Add `.vole/workflows/agent-revise.yaml`: when `rodent-reviewer` posts a summary mentioning `@rodent-coder` (only when open findings remain), run the same shared coding job to revise the contributor branch and reply on each finding thread.
- Update AGENTS guidance: coder replies on open findings and never resolves them; reviewer verifies the next head and resolves fixed findings; ordinary comments remain discussion.
