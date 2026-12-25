---
title: "ci: key prepared images by build inputs"
state: merged
author: keenan
base: main
head: 7db48e9b85e1bfc4d5323d78002a17343d5b2c61
head_ref: quality/structural-image-key
created: 2026-12-25T17:46:58Z
merged_base: 4617fa6ee9ce8ee0292c43899e2f0c1143aedd88
merged_head: 7db48e9b85e1bfc4d5323d78002a17343d5b2c61
merged_by: keenan
merged_at: 2026-12-25T17:47:45Z
---
Key runner-local prepared images by a structural digest of the definition's build-affecting fields instead of the raw definition bytes.

- ImageDigest remains the exact bytes pinned with a run; ImageBuildDigest canonicalizes platform, bootstrap, build defaults/steps/environments, image environment, and policy.
- Comments, formatting/whitespace, map ordering, and the definition name no longer force a full image rebuild; any build-affecting edit still gets a new image name.
- Tests cover comment/whitespace/name reuse and changed step, environment, bootstrap, and platform invalidation.

All branch CI jobs pass (Linux amd64, macOS arm64 after retrying a transient boot timeout, Windows amd64).
