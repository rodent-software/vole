---
title: "Batch review comment writes into one metadata commit"
state: merged
author: rodent-coder
base: main
head: d2c247c4694afda187029a935053f683bda00de9
head_ref: agent/rodent-coder/issue-01MB523XSY4QP0ZMFHDYBJAK0C
closes:
  - 01MB523XSY4QP0ZMFHDYBJAK0C
created: 2026-12-31T03:32:06Z
merged_base: 75dcf5cf55532ae931b706cf9210a13831f6d729
merged_head: 51fbb70923b160c2a78e9d6d2049e5f44a33f7c8
merged_by: keenan
merged_at: 2026-12-31T03:59:09Z
---
Adds `vole change comment --batch` and `metadata.WriteRequestReview` to write a review summary, top-level comments/findings, replies, resolutions, and attachments in one validated metadata commit and one push.

- Accepts structured JSON or YAML payloads with anchors and kinds matching individual commands.
- Preserves IDs, timestamps, anchors, reply/thread validation, and attachment handling.
- Reports created comment IDs and resolved thread IDs.
- Skips the unnecessary roster SSH lookup for non-approval change commands.
- Adds tests for atomic batch writes, rejection without partial commits, CLI output, and server-side observation of each finding event from one push.
- Regenerates `docs/cli.md` and updates change request documentation.
