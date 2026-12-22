---
title: "Move the container image definition into the Vole repository"
state: closed
author: keenan
created: 2026-12-22T22:20:32Z
assignees:
  - keenan
---
The GitHub mirror publishes the Vole server image to GHCR, but its Dockerfile, container configuration, and entrypoint live in the rodent-software/.github automation repository. The image definition describes Vole's own source build and should live beside the code it builds so changes to the build, configuration, and packaging stay together.

Acceptance:
- deploy/docker holds the Dockerfile, entrypoint, and image configuration, with .dockerignore at the repository root.
- The deployment check covers the container files and Dockerfile COPY sources.
- The GitHub mirror workflow builds from the Vole source tree instead of copying container files from .github.
