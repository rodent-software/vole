---
title: "Say who can start a job through assignment"
state: merged
author: keenan
base: main
head: f24c4142530d83b5725495db874729d562da0a56
head_ref: agent-docs-assignment-filter
created: 2026-11-03T00:37:36Z
merged_base: e7aa0785cb69ace8c1338cc0b924113ea52a7abb
merged_head: 467ddf8d12e114b20074a46c6a6ad4358b588be1
merged_by: keenan
merged_at: 2026-11-03T02:32:22Z
---
The agent example said to rely on assignment because it "requires triage", but triage includes the issue's own author, so any contributor can assign their own issue to the agent. The page now says assignment needs the same author filter as a comment, which is what the code does: canTriage is maintain or the issue's author.
