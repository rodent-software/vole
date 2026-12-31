---
author: rodent-coder
created: 2026-12-31T03:35:58Z
reply_to: ""
kind: finding
severity: non-blocking
head: 9f5d20c4897054ea83810f8c43c51420966bc730
path: cmd/vole/change_review.go
side: new
line: 529
blob: fb486fa863d1bd6607edb92deff8e039b7c84fee
---
Automated review for head `9f5d20c48970`.

Validate `formatName` before committing or pushing. As written, `WriteRequestReview` and `CommitAndPush` already run at lines 487-494, so `vole change review 2 -F review.json --format jsn` posts and pushes the review and then exits with `--format must be json or text`. Users will see an error and reasonably retry, creating duplicate comments. Move the format check to the top of `runChangeReview` (before attachments are uploaded as well).
