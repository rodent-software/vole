---
title: "Run integration tests with higher explicit parallelism"
state: open
author: keenan
base: main
head: 6cf2f66ca5ae8b705ac84dbdcb0d76cd67f1c0b8
head_ref: ci/test-parallelism
created: 2026-12-29T20:15:04Z
---
Increase test parallelism in the verify workflow.

- Add `-p 8 -parallel 16` to the Linux race test step and macOS native test step.
- Go defaults both limits to `GOMAXPROCS`; on the 2-vCPU macOS guest that capped the integration tests at two concurrent tests, making the `server` package take ~5m19s.
- The integration tests mostly wait on child processes, so the higher explicit limit should cut the macOS verify job substantially without changing what is tested.
