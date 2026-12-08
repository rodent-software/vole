---
author: keenan
created: 2026-12-08T17:59:28Z
reply_to: ""
---
The check failure is the runner, not this branch. Run `01M9BCSR` (and the retries) were leased by `ci-runner-1`, whose binary predates #452: it reports `from: "paca://..." is a URL, not an image reference` while this branch's server, validation and local runner accept it. A runner started from this branch with `PACA_REMOTE=ssh://git@rodent.software/base-images.git` built the verify image from the hosted Go base in a Paca VM and ran the steps.

The `base-images` repository is created and populated on the instance (`paca://rodent.software/base-images/images/...`), with alpine 3.22.8, debian bookworm and Go 1.27.4 for amd64 and arm64. The digests are pinned in `.vole/images` and listed in `docs/images.md`. `go test ./...` passes locally.

Upgrade/restart `ci-runner-1` to a build that includes #452, then re-run the checks. Do not land this branch on the old runner.
