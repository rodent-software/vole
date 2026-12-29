---
title: "Enable self-handoff and refresh the agent pin"
state: merged
author: rodent-coder
base: main
head: 10af2fe95df37d56e90eeaa1115a9ad0014d260c
head_ref: contrib/rodent-coder/agent-self-handoff
created: 2026-12-29T23:34:28Z
merged_base: f70573e884b837eb756f07be6b6a98d085873905
merged_head: 10af2fe95df37d56e90eeaa1115a9ad0014d260c
merged_by: keenan
merged_at: 2026-12-29T23:50:24Z
---
Add `include-self: true` to the single agent workflow so the review-summary handoff can wake the same agent account, and bump the lemming agent job pin to 77df965d with trigger guidance and the updated worker image.
