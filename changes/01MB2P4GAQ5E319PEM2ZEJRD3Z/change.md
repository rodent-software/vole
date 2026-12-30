---
title: "Wire conflict repair into the agent workflow"
state: merged
author: rodent-coder
base: main
head: 94d0d82958ea3c4b3e69fa1107066d5221335a3b
head_ref: contrib/rodent-coder/wire-conflict-repair
created: 2026-12-30T05:18:00Z
merged_base: 6e3753bcc976a1bd14daea6f6a680291b0ee9672
merged_head: 94d0d82958ea3c4b3e69fa1107066d5221335a3b
merged_by: keenan
merged_at: 2026-12-30T05:48:26Z
---
Wire the conflicted change-request event now that the Vole server and CLI support it, and refresh the shared agent job/image pin.

- Add `conflicted` to `on.change-request.types` so Vole's conflict event wakes the agent to resolve the merge conflict on the existing branch.
- Pin `lemming/.vole/jobs/agent.yaml` at `fe68c4cc5b6b98576ea088a664bfdc4be452c0fa`, whose worker image carries the latest Vole CLI and the maintainer shared-branch/conflict-repair lemming build.
