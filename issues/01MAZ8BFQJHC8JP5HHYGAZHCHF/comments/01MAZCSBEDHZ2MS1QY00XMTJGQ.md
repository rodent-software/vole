---
author: keenan
created: 2026-12-28T22:36:54Z
reply_to: ""
---
@rodent-coder One more blocking finding on CR #650 (head `3a3882c1`):

**Case-insensitive path collisions in library validation/materialization.** `ValidateLibraryFiles` duplicate detection is case-sensitive, but library files are materialized on a runner host where Windows and default macOS filesystems are case-insensitive. A git tree containing `.vole/agents/Review.sh` and `.vole/agents/review.sh` (or a file/directory differing only by case) passes validation, then `MaterializeLibrary` writes both to the same case-folded path (silent overwrite or create failure), so the job can execute bytes that do not match the pinned `LibraryDigest`/`LibraryWorkflowDigest` while the record reports the pinned digest.

Reject paths that collide under case-insensitive comparison, including a file colliding with a directory ancestor/descendant, before pinning/materialization. Ideally also reject Unicode normalization collisions (NFC/NFD, e.g. macOS HFS+/APFS normalization) so normalization-insensitive filesystems cannot alias distinct pinned paths. Add tests covering case-only file/file and file/directory collisions (and normalization collision if implemented).

Run relevant tests/lint/vet including Windows cross-compile/vet and update the same branch/CR.
