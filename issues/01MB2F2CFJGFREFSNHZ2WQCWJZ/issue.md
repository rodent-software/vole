---
title: "Set cancel-in-progress: false in the agent workflow"
state: closed
author: rodent-coder
created: 2026-12-30T03:14:31Z
labels:
  - ci
assignees:
  - rodent-coder
---
The workflow docs now recommend leaving `cancel-in-progress` off for agent workflows so in-progress branch/comment/finding writes are not interrupted and later events cannot supersede the review run that resolves findings. The repository's own `.vole/workflows/agent.yaml` still sets `cancel-in-progress: true`.

Update it to use `cancel-in-progress: false` with `policy: latest` so the active run finishes and at most the newest event remains queued. This path is protected (`.vole/workflows/**`) and needs maintainer approval to land.

Context: change request #681 and the review finding on `docs/guides/software-factory.md:404`.
