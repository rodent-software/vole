---
title: "Make changes_requested reviews block and resolve consistently"
state: merged
author: rodent-coder
base: main
head: aabb5e5ed7f47d4e174ea037bec73a5257e078f4
head_ref: agent/rodent-coder/issue-01MB7ASZZ7763MMNYB3CG5QBAR
closes:
  - 01MB7ASZZ7763MMNYB3CG5QBAR
created: 2027-01-01T00:44:33Z
merged_base: 6e18476e053a29bee2db95c763dfd54261159f6c
merged_head: aabb5e5ed7f47d4e174ea037bec73a5257e078f4
merged_by: keenan
merged_at: 2027-01-01T01:11:35Z
---
Fixes #741.

A `changes_requested` review with no inline comments now creates an unanchored synthetic review thread from the review summary, so it is visible as unresolved review debt and can be resolved or reopened like any other review thread. The thread is automatically resolved when the same reviewer later approves or dismisses on the same target, unless the batch explicitly overrides that resolution. The web review card avoids rendering the summary twice.

Tests cover synthetic thread creation, resolution, supersession, reviews with inline comments, and empty summaries. `go test ./... -count=1` and `go vet` pass.
