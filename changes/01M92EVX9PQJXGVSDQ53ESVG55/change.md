---
title: "Source Vole secrets in Paca steps"
state: merged
author: keenan
base: main
head: bee3f6e000a2c93d72020d5e3d5b1895ea4229d2
head_ref: fix/paca-secrets
created: 2026-12-05T06:39:35Z
merged_base: 5f27d00dc4f49e31fe0b57ae10f2b240e1624d79
merged_head: 01d607d538e970b60b8139ec9253df75a54d4fe4
merged_by: keenan
merged_at: 2026-12-05T16:12:53Z
---
Fixes a correctness gap in the Paca executor: `Spec.SecretsFile` was accepted
but ignored.

- `sandbox.Exec` now calls `execute.StepScript(script, secrets)`, so every step
  sources the `/run/vole/secrets.env` file the runner/local runner wrote.
- `Start` rejects a secrets path that is not absolute in the guest.
- The fake-CLI test asserts the source line is in the exec invocation.

This is required before signing/keychain steps can receive a certificate or
password. `go test ./...` passes.
