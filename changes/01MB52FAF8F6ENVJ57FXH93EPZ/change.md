---
title: "Batch review comment writes into one metadata commit"
state: open
author: rodent-coder
base: main
head: edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2
head_ref: agent/rodent-coder/issue-01MB523XSY4QP0ZMFHDYBJAK0C
closes:
  - 01MB523XSY4QP0ZMFHDYBJAK0C
created: 2026-12-31T03:32:06Z
---
Adds `vole change review` / `vole change comment --batch` and `metadata.WriteRequestReview` to write a review summary, top-level comments/findings, replies, resolutions, and attachments in one validated metadata commit and one push.

- Accepts structured JSON or YAML payloads with anchors and kinds matching individual commands.
- Preserves IDs, timestamps, anchors, reply/thread validation, and attachment handling.
- Reports created comment IDs and resolved thread IDs.
- Skips the unnecessary roster SSH lookup for non-approval change commands.
- Adds tests for atomic batch writes, rejection without partial commits, CLI output, and server-side observation of each finding event from one push.
- Regenerates `docs/cli.md` and updates change request documentation.
