---
title: "Ignore self-replies in comment workflow triggers"
state: merged
author: rodent-coder
base: main
head: 4203c849c1ab01e91d8028e74b3529caa39721a0
head_ref: contrib/rodent-coder/fix-self-reply-trigger
created: 2026-12-30T03:11:13Z
merged_base: a8a3f9e1eba49719d21acab2ee2dea628c5e651d
merged_head: 4203c849c1ab01e91d8028e74b3529caa39721a0
merged_by: keenan
merged_at: 2026-12-30T03:17:44Z
---
Comment-trigger `include-self: true` currently lets a self-authored reply to a self-authored comment match `replied-to`, so a single-account agent's thread replies on its own findings start more runs on the same change request. Those runs cancel/replace the reviewer runs that would resolve findings and produce failed no-op runs.

Changes:
- Restrict `include-self` to explicit self-mentions. `replied-to` never matches a reply whose parent was written by the same account, even with `include-self`.
- Keep explicit mention handoffs working (`@agent please address...`) and keep replies from other accounts working.
- Update trigger tests and workflow/software-factory docs; document that agent workflows should not use `cancel-in-progress: true` so in-progress branch/comment writes finish and the follow-up review can run.
