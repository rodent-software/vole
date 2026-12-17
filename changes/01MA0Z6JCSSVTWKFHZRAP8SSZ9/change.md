---
title: "Use guest slugs in Vole's workflows"
state: merged
author: keenan
base: main
head: 035e7ce8170f466de80e93cd6bebd33f41b24e8d
head_ref: workflow-guest-slugs
closes:
  - 01MA0Z5WGJB59SJYT4KA8SF33F
created: 2026-12-17T03:02:14Z
merged_base: 1d1689f8c7d88322f89f456bbb1c5bf3e6b31e41
merged_head: 035e7ce8170f466de80e93cd6bebd33f41b24e8d
merged_by: keenan
merged_at: 2026-12-17T05:10:26Z
---
Updates the three .vole/workflows job definitions to use guest: linux-amd64 instead of the legacy platform/architecture pair. Verified with go run ./cmd/vole workflow check (ok: 3 workflow(s)).
