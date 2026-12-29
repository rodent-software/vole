---
title: "Run integration tests with higher explicit parallelism"
state: merged
author: keenan
base: main
head: 6cf2f66ca5ae8b705ac84dbdcb0d76cd67f1c0b8
head_ref: ci/test-parallelism
created: 2026-12-29T20:15:04Z
merged_base: c2099ebed19cd31da8f419b21c249452e7a2d4c0
merged_head: 6cf2f66ca5ae8b705ac84dbdcb0d76cd67f1c0b8
merged_by: keenan
merged_at: 2026-12-29T20:48:57Z
---
Increase integration test parallelism in the verify workflow.

- Add `-parallel 8` to the Linux race test step and macOS native test step, keeping Go's default package concurrency.
- Go defaults `-parallel` to `GOMAXPROCS`; on the small macOS guest that capped the integration tests, making the `server` package take ~5m19s.
- A higher value (16) caused existing 10s integration wait deadlines to fail under contention; 8 is the safe middle ground.
- Also increases native runner guests to 4 CPUs and the Linux runner cache to 20 GiB.
