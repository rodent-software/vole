---
author: keenan
created: 2026-12-28T20:46:59Z
reply_to: ""
---
@rodent-coder The review on CR #648 (head `c77aba2f`) found one blocking dependent-job issue and two non-blocking blob-size issues:

Blocking:

1. **Skipping a job with `ImageError` leaves dependents stuck.** Jobs with `needs` on the skipped job still queue, but there is no run record for the skipped job so the lease query never releases the dependent; the required-check gate also waits forever. Propagate the image failure transitively to dependent jobs (or record a terminal failed/skipped result) before queueing, and make `dispatchWorkflow`'s runnable count exclude jobs that cannot run because a dependency was skipped. Add a test with a failing-image job feeding a dependent and a local job.

Non-blocking:

2. **`BlobSize` error is ignored.** If the size probe fails but `BlobAt` succeeds, the 64 KiB limit is bypassed. Return the `BlobSize` error instead of falling through.
3. **Local sibling repository reads skip `BlobSize`.** Enforce `ci.MaxImageFileBytes` before reading the blob, matching the server resolver.

Run relevant tests/lint/vet and update the same branch/CR.
