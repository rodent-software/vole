---
title: "Pin factory jobs to the Go worker release"
state: open
author: keenan
base: main
head: a90f620e1e6163959562cd6cc24e4a12ab78f494
head_ref: ci/update-factory-pin
created: 2026-12-29T02:52:32Z
---
Pin `.vole/workflows/agent.yaml` and `.vole/workflows/reviewer.yaml` to factory commit `e6373ceb0388c77db430b37200e9f1b4e9064348`.

That factory commit switches the shared job definitions from shell wrappers to the Go `factory implement` / `factory review` binary built into the shared agent image, and adds CI/tests to the factory repository.
