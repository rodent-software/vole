---
title: "Build with the Go 1.27.4 toolchain"
state: merged
author: keenan
base: main
head: 7c02af12901dbbdbfffcb1053216aa22780a12ad
head_ref: ci/go-1.27.4
created: 2026-11-12T19:14:55Z
merged_base: 50423b7f382edb08fedba068ceff126c367805d0
merged_head: 7c02af12901dbbdbfffcb1053216aa22780a12ad
merged_by: keenan
merged_at: 2026-11-12T19:35:33Z
---
`govulncheck` fails every verify run with GO-2026-6859, a reachable net/http vulnerability in the Go 1.27.3 standard library. The advisory lists the fix in Go 1.27.4.

This moves the toolchain pin and both workflow images to 1.27.4:

- `go.mod` now pins `toolchain go1.27.4`.
- `.vole/images/verify.yaml` and `.vole/images/release.yaml` use `golang:1.27.4-bookworm` by index digest `sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea`, so the compiler and standard library match the pin.
- The `FuzzParseImage` seed, the getting-started toolchain requirement, and the `registries.conf` example carry the same version.

## Checks

- `./vole workflow run verify` passes end to end on this branch, including `govulncheck`, the packages, the CLI reference diff, and the race test suite.
- `govulncheck` reports 0 reachable vulnerabilities. It still notes 2 unreachable package findings and 1 unreachable module finding, which it does not count as failures.
