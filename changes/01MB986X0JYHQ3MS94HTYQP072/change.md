---
title: "Fix macOS image build PATH and verify test parallelism"
state: merged
author: keenan
base: main
head: d126473f7cec15b3ec0b9ba74bd6a43b4e662d90
head_ref: fix-macos-image-go-path
closes:
  - 01MB9862CESA4YR4M5GJF52JYT
  - 01MB99HF3CTCJCPZCT8YXQPWN0
created: 2027-01-01T18:29:20Z
merged_base: c8fef28e7c0f808c7b46a7272adf69ccc342e317
merged_head: d126473f7cec15b3ec0b9ba74bd6a43b4e662d90
merged_by: keenan
merged_at: 2027-01-01T19:10:27Z
---
The macOS guest agent environment does not include `/usr/local/bin` in PATH. The Go install step in `.vole/images/macos-base.yaml` creates `/usr/local/bin/go` and then runs `go version`, which exited 127 during the image build for run 01MB9749V8YNDFCTGYSF5JE4HZ. Prepend `/usr/local/bin` to PATH within that build step.

The same change also restores `-parallel 8` for the macOS verify job (Linux remains at 16): the server package integration tests time out waiting for runs at 16 on the macOS guest.

Verified with `vole workflow check`; all three workflow checks for head d126473f pass, including the native macOS suite.
