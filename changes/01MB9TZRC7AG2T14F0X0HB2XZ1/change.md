---
title: "Pin UI review job to baseline-aware prompt and request_changes"
state: merged
author: keenan
base: main
head: 133cffc16d9acdc9be529c6dfa23eb1a3b72c707
head_ref: chore/ui-review-pin-f6f86e1
created: 2027-01-01T23:57:28Z
merged_base: 247650e2e3bec40906bd6bd01fe020b1c3b4b225
merged_head: 133cffc16d9acdc9be529c6dfa23eb1a3b72c707
merged_by: keenan
merged_at: 2027-01-02T00:04:36Z
---
Bump the UI review workflow pin to lemming `f6f86e11`, which adds `review.request_changes` for cross-cutting blocking findings, keeps non-blocking observations advisory, and tells the reviewer to inspect committed baselines/responsive CSS before flagging missing or reflowed controls.

This replaces closed test CR #762, which already verified artifact retrieval and the automatic `change-request-review` -> `rodent-coder` fix-loop handoff.
