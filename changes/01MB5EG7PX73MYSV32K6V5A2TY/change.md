---
title: "Trigger the agent on submitted reviews requesting changes"
state: merged
author: keenan
base: main
head: 29fc77e2e0f171ef2668f638b470edb42a326405
head_ref: feat/review-trigger
created: 2026-12-31T07:02:19Z
merged_base: 9a6c40384aac2cfbfd17e211541b65428b734d25
merged_head: 29fc77e2e0f171ef2668f638b470edb42a326405
merged_by: keenan
merged_at: 2026-12-31T07:02:39Z
---
Wake the reviewer/coder agent from the new change-request-review trigger when a submitted review requests changes, instead of relying on per-finding comment triggers or review summary mentions.
