---
title: "test: cover web writes/uploads, SSH admin, CLI flows, and runner helpers"
state: merged
author: keenan
base: main
head: f61fcba3b4a4b18167fc9ab4ee86c78a9f3f83c2
head_ref: quality/coverage-round3
created: 2026-12-26T19:41:19Z
merged_base: b8294b8f96434e5e26f406b58d7ad32a4212e105
merged_head: f61fcba3b4a4b18167fc9ab4ee86c78a9f3f83c2
merged_by: keenan
merged_at: 2026-12-26T19:42:24Z
---
Raise statement coverage from 60.1% to 69.2% and raise the verify floor from 59.5% to 68.5%.

- `server/web`: cover auth pages/ceremonies and logout, run pages/live/logs/artifacts/coverage, issue/request attachments and release uploads, request target/issues/merge/state writes, workflow dispatch, run actions, code search, runner status, change status, and request memo.
- `server/ssh`: exercise admin authentication, account/repo/ACL commands, JSON and text rendering, usage errors, and audit refusal paths.
- `ci/agent`: cover session helpers, cache mounts, runCommand exit/timeout/cancellation/heartbeat/disk guard paths, exec steps, log streaming, publishing validation, and sandbox stopping.
- `cmd/vole` and `client`: exercise issue and change local flows with a local git repository and fake whoami transport, plus branch metadata, request resolution, head resolution, channel, and run helpers.
