---
title: "quality: run verify on every platform"
state: merged
author: keenan
base: main
head: c6537690779e4728428385dbb9f5f2ae300060f2
head_ref: quality/remove-spikes-and-platform-ci
created: 2026-12-25T08:14:03Z
merged_base: 9fa2bf73c9638ad550419801f653e67d86350c16
merged_head: c6537690779e4728428385dbb9f5f2ae300060f2
merged_by: keenan
merged_at: 2026-12-25T08:17:48Z
---
Remove image storage from Vole and run the verify suite natively on Linux amd64, macOS arm64 and Windows amd64 for every push and change request.

- Run native macOS and Windows verify jobs alongside the Linux gate; pin Linux jobs to the `linux-kvm` runner and Windows jobs to the `hyperv` runner.
- Add shared platform test images, including the Windows verify image with Go and MinGit already installed.
- Make tests portable across Windows and macOS: file URLs and share paths, Windows secret file ACL/owner handling, server `Close` draining watcher loops, macOS fake-runtime fixtures using linux/amd64, config fixture paths and runner file-descriptor limits.
- Add golangci-lint configuration and raise the coverage floor to 51.5% (actual CI 51.9%).
- Add broader tests across server/web, cmd/vole, client, ci/agent, forge/landing, server/ssh and helper packages.
