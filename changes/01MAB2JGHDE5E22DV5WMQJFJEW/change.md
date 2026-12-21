---
title: "Accept windows-amd64 guests and advertise them on Windows runners"
state: merged
author: keenan
base: main
head: 60e73f09e35ea38828521abaf9f5254839f87869
head_ref: windows-guest-contract
closes:
  - 01MAB2GDRZBW24FGZ5P9S1RH6J
created: 2026-12-21T01:13:36Z
merged_base: 073f9f5588885827037e0fee5de10d2d1a801110
merged_head: 60e73f09e35ea38828521abaf9f5254839f87869
merged_by: keenan
merged_at: 2026-12-21T01:20:04Z
---
Paca supports Windows amd64 VHDX guests on Windows Hyper-V/HCS hosts, but Vole refused `windows` at workflow validation and only advertised `linux/amd64` on Windows hunters when Linux guest assets were installed.

This slice allows `windows-amd64` as a guest slug and runner contract, rejects unsupported pairs such as `windows-arm64`, and advertises `windows/amd64` on a Windows amd64 host independently of Paca's Linux HCS assets. `linux/amd64` is still advertised when those assets are installed, and Windows guests remain unavailable on Linux and macOS hosts.

Verified with `go test ./ci/... ./cmd/vole` and `go run ./cmd/vole workflow check`. This is the first slice of Windows runner support; the executor/agent execution changes are stacked on this branch.
