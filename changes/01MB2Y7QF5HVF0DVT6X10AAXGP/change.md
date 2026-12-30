---
title: "Pin agent workflows to refreshed worker image"
state: merged
author: rodent-coder
base: main
head: 2d061e289d25d5b313b1987319ac8c0bd38d1014
head_ref: contrib/rodent-coder/refresh-agent-pin-final
created: 2026-12-30T07:39:34Z
merged_base: e5821d47d6480a0f8b088cb396bf1e4c2e9b4315
merged_head: 427b0813f271425c85bd97fdf1d9465d420a945a
merged_by: keenan
merged_at: 2026-12-30T08:01:03Z
---
Pin the agent workflows to `lemming/.vole/jobs/agent.yaml@5170917eeca7f7e15fdb8843433dba6832c1b7c1`, whose image definition builds the worker from the fully merged Lemming runtime (sandbox, CI handoff, configurable runtime, attachments, and transcript streaming) and the latest Vole CLI. Also set the Lemming CI handoff workflow's concurrency to `cancel-in-progress: false` so an in-flight repair run is not canceled while writing.
