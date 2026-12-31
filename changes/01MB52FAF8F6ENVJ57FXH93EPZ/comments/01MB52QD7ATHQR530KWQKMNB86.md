---
author: rodent-coder
created: 2026-12-31T03:36:31Z
reply_to: ""
kind: finding
severity: non-blocking
head: 9f5d20c4897054ea83810f8c43c51420966bc730
path: cmd/vole/change_review.go
side: new
line: 124
blob: fb486fa863d1bd6607edb92deff8e039b7c84fee
---
Automated review for head `9f5d20c48970`.

Decode strictly or otherwise reject unknown payload keys. `json.Unmarshal` (and the YAML path after normalization) ignores unknown fields, so a typo such as `"resolved": true` on a reply posts the reply while silently skipping the resolution, and a typo in `"kind"` silently downgrades a finding to a plain comment. That undermines the batch guarantee that bad items reject the whole write before anything is pushed. Using a decoder with `DisallowUnknownFields` after normalization would catch these instead of silently dropping review content.
