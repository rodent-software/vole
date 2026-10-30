---
author: keenan
created: 2026-10-30T18:09:39Z
reply_to: ""
---
One conflict to expect, so nobody spends time on it.

#110 also rewrites the fuzz paragraph in `CONTRIBUTING.md` — that is the sentence
naming which packages have fuzz targets. Whichever of the two lands second will
not apply cleanly, and the resolution is not a compromise: keep the longer list.

```
server/ssh, server/githttp, server/pages, server/web, core/lfs, metadata, ci
```

Nothing else collides. This change adds `ci/fuzz_paths_test.go` rather than
extending `ci/fuzz_test.go`, which is what #110 touches, and it is the only one of
the two that changes `go.mod`.
