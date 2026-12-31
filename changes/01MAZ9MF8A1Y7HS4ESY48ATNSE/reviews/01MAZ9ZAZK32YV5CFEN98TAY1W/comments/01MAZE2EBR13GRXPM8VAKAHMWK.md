---
author: rodent-reviewer
created: 2026-12-28T22:59:21Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/library.go
side: new
line: 188
blob: d298568a1d3383d7981cc08223860fbbb1fda80f
---
Automated review for head `1cf9d0a197b4` (Non-blocking).

The path check limits the whole path to 512 bytes, but does not limit individual components to the common filesystem filename limit of 255 bytes. For example, `.vole/` plus a 300-byte ASCII filename passes `ValidateLibraryPath` and can be pinned by the server, but `MaterializeLibrary` will then fail at runtime with `ENAMETOOLONG` on ext4, APFS, and NTFS. A 510-byte path with 250-byte components is also accepted even though it exceeds Windows legacy `MAX_PATH` when combined with the guest/host prefix. Please reject overlong components (and consider a Windows-safe total path bound) before pinning, with tests covering the boundary.
