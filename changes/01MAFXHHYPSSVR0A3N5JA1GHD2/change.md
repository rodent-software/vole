---
title: "Move the container image definition into the source tree"
state: merged
author: keenan
base: main
head: 8ccb9d9ca03064aecfed436c316b5d5454bc3f58
head_ref: container-image-in-source
closes:
  - 01MAFXF2PKENR0HW72NPZQQ51Y
created: 2026-12-22T22:21:54Z
merged_base: a90cb029f70703406646ee75b9769023695c60da
merged_head: 756ea55eb46c667ee06664afd18e0a6e00f050cb
merged_by: keenan
merged_at: 2026-12-22T22:25:01Z
---
Moves the server image's Dockerfile, entrypoint, and default configuration from rodent-software/.github into deploy/docker, where the source they build is. Restores the repository-root .dockerignore and extends scripts/check-deploy.py so the Dockerfile COPY sources, image configuration, and entrypoint are checked on every push like the other deployment files.

The GitHub mirror workflow still builds the copies in .github for now. After this lands, .github should switch the build to src/deploy/docker/Dockerfile and remove containers/vole; changing it before the source tree has the files would break the scheduled image build.

Verification:
- python3 scripts/check-deploy.py
- python3 scripts/check-links.py
- vole workflow check
- sh -n deploy/docker/entrypoint.sh

vole workflow run verify could not complete: its Paca copy-in failed with 'No space left on device' in this environment.
