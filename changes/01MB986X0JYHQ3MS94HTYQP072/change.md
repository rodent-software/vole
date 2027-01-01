---
title: "Fix macOS base image Go step PATH"
state: open
author: keenan
base: main
head: 2146b01dd61565bcd3c2a3a8f76c7b2e88db5085
head_ref: fix-macos-image-go-path
closes:
  - 01MB9862CESA4YR4M5GJF52JYT
created: 2027-01-01T18:29:20Z
---
The macOS guest agent environment does not include `/usr/local/bin` in PATH. The Go install step in `.vole/images/macos-base.yaml` creates `/usr/local/bin/go` and then runs `go version`, which exited 127 during the image build for run 01MB9749V8YNDFCTGYSF5JE4HZ.

Prepend `/usr/local/bin` to PATH within that build step. Job steps already set PATH to include `/usr/local/bin`, so the built image exposes Go to them as intended.

Verified with `vole workflow check`; the change request branch CI will build the new macOS image and run the native macOS tests.
