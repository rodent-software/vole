---
title: "Remove review migration utility and legacy finding leftovers"
state: merged
author: keenan
base: main
head: 9a6c40384aac2cfbfd17e211541b65428b734d25
head_ref: chore/remove-review-migration
created: 2026-12-31T06:49:27Z
merged_base: 2301673930f058a71314444b2fe24302227aeffa
merged_head: 9a6c40384aac2cfbfd17e211541b65428b734d25
merged_by: keenan
merged_at: 2026-12-31T06:49:41Z
---
All repositories on the forge have been migrated to submitted reviews. Remove the one-time migration utility and legacy finding parser/fields, remove the comment kinds trigger filter, rename the review-thread merge-gate setting and admin commands, and update docs to the clean comments-vs-reviews model.
