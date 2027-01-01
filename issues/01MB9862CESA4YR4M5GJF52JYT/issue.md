---
title: "macOS base image build fails: go command not found after Go install"
state: closed
author: keenan
created: 2027-01-01T18:28:52Z
labels:
  - bug
  - ci
assignees:
  - keenan
---
The macOS arm64 verify job fails during image build of `.vole/images/macos-base.yaml` after the Go toolchain step added in "ci: preinstall pinned tools and Go into CI images".

Step 2/3 unpacks Go and creates `/usr/local/bin/go`, then runs `go version`. Build steps inherit the macOS guest agent environment, whose PATH does not include `/usr/local/bin`, so the step exits 127 with `go: command not found`.

Reproduction: rerun run 01MB9749V8YNDFCTGYSF5JE4HZ after the runner VM slot is free; setup log shows step 2/3 failing at `go version`.

Fix: add `/usr/local/bin` to PATH for the build step (jobs already set PATH to include it).
