---
title: "Install test tools in the Vole release image"
state: merged
author: keenan
base: main
head: d41fb8258302fc28645b5495b5fde75de25d82f7
head_ref: fix/release-image-tools
created: 2026-12-24T18:36:36Z
merged_base: 4c5d2b1e8bc02e74d8a70e461f79ab8071821dba
merged_head: d41fb8258302fc28645b5495b5fde75de25d82f7
merged_by: keenan
merged_at: 2026-12-24T18:46:07Z
---
The v0.5.0 release path failed in the test step because the release PacaFile omitted openssh-client (the server SSH tests spawn ssh) and git-lfs (the LFS tests need it). Install the same test tooling as the verify image alongside the packaging tools, and correct the stale Debian comment.
