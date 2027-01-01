---
title: "Fix macOS base image Go step PATH"
state: open
author: keenan
base: main
head: d126473f7cec15b3ec0b9ba74bd6a43b4e662d90
head_ref: fix-macos-image-go-path
closes:
  - 01MB9862CESA4YR4M5GJF52JYT
  - 01MB99HF3CTCJCPZCT8YXQPWN0
created: 2027-01-01T18:29:20Z
---
The macOS guest agent environment does not include `/usr/local/bin` in PATH. The Go install step in `.vole/images/macos-base.yaml` creates `/usr/local/bin/go` and then runs `go version`, which exited 127 during the image build for run 01MB9749V8YNDFCTGYSF5JE4HZ.

Prepend `/usr/local/bin` to PATH within that build step. Job steps already set PATH to include `/usr/local/bin`, so the built image exposes Go to them as intended.

Verified with `vole workflow check`; the change request branch CI will build the new macOS image and run the native macOS tests.
