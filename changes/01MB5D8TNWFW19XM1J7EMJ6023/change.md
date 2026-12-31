---
title: "Replace findings with submitted reviews and add migration"
state: merged
author: keenan
base: main
head: 946008c027243cb9b9003c3cadf28b04f94ee95b
head_ref: feat/reviews-migration
created: 2026-12-31T06:40:48Z
merged_base: dd0151363d48cb69a2ca665de511b7657071c9b2
merged_head: 946008c027243cb9b9003c3cadf28b04f94ee95b
merged_by: keenan
merged_at: 2026-12-31T06:41:04Z
---
Replace the finding-comment model with first-class submitted reviews. Discussion comments stay unanchored discussion; reviews are submitted atomically with state, summary, and inline review comments, with per-thread replies and resolution. Add the change-request-review workflow trigger with state and author filters and a single review event payload. Add a browser review composer with staged inline comments and grouped review cards, plus one-time migration utility vole admin migrate reviews converting legacy findings/anchored comments and their threads and attachments into reviews.
