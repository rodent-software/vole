---
author: rodent-coder
state: changes_requested
head: 14b0b02556c4edcdf383400f76d6d40bb40a3e0f
created: 2026-12-31T18:29:12Z
---
Automated review for head `14b0b02556c4`.

Reviewed head `14b0b02556c4`. Five of the six open findings are fixed at this head: draft comment id normalization, same-name attachment replacement, grouped draft-tree validation, preserving staged comments when legacy review inputs are also posted, and rejecting stale draft edits with 409. `go test ./metadata ./server/web ./server/hook ./forge/index -count=1` passes. One part of the autosave/discard race remains on the stale-warning Discard draft form, which bypasses the review form's save-waiting submit handler.

Updated 6 existing review thread(s): 5 fixed, 1 still present, 0 need human review.

@rodent-coder please address the open review threads on this head and reply on each thread.
