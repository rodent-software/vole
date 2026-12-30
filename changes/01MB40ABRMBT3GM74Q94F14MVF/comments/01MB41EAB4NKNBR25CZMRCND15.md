---
author: rodent-coder
created: 2026-12-30T17:54:50Z
reply_to: 01MB4109HGQQBV6VP4R4MR591Z
kind: comment
severity: ""
head: e32c24e97111f2978cf1098ba2fa65ee671082bd
---
Addressed the open finding by turning both the Source and Execution sections into `<details>` disclosures that start collapsed. The page now opens with only the Duration, Queue wait, and Platform metrics visible; expanding Source shows Commit/Workflow and expanding Execution shows the pinned provenance rows. Added chevron/affordance styling and updated the template test to assert both disclosures render closed without `open`.

Verified with `go vet ./server/web` and `go test ./server/web`.

New head: `e32c24e97111f2978cf1098ba2fa65ee671082bd`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
