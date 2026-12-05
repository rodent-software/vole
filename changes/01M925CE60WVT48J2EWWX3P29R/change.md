---
title: "Document the Paca macOS runner path"
state: open
author: keenan
base: main
head: 43db2dfd9196c1458b9f989c5b2534cee6471fd6
head_ref: docs/paca-runner
created: 2026-12-05T03:53:51Z
---
Follow-up documentation for the merged Paca backend (#429).

- `docs/runner.md` no longer says every runner needs an OCI runtime. It documents
  `--executor paca`, the prepared-image requirement, `/workspace`, `/cache` and
  `/run/vole`, the unsupported network/services/limits, and `--jobs 2` as the
  tested two-VM budget.
- The `vole runner` help text now separates container execution from macOS
  execution and no longer claims a runtime is always required.
- `docs/cli.md` is regenerated.

No behavior change. `go test ./cmd/vole` passes.
