---
title: "Address #497: ci: use Paca egress network policy in workflows"
state: merged
author: rodent-coder
base: main
head: 4396eafdaef4205046acd21492d1e99e51e1060f
head_ref: ci/merge-645
closes:
  - 01MA5PN8K81AESV6AZ5K6FNS6B
created: 2026-12-28T04:52:36Z
merged_base: 824c308b6249316b95445825342f7fa3d7a1eb6b
merged_head: c2099ebed19cd31da8f419b21c249452e7a2d4c0
merged_by: keenan
merged_at: 2026-12-29T20:40:10Z
---
Automated implementation by `rodent-coder` for issue `01MA5PN8K81AESV6AZ5K6FNS6B`.

Run: `01MAXCFC64FQYMNJFBCZ969RQ0`

### Summary

Implemented Paca egress network policy support end to end.

### Changes
- **Workflow syntax**
  - Added per-job `policy:` / `policy-file:` declarations (plus `egress-policy:` / `network-policy:` aliases).
  - Supports `closed` / `open` presets, `.vole/policies/<name>.yaml` files, and inline v1 policy mappings with explicit IP/CIDR rules.
  - Policy declaration implies `network: bridge`; combining it with `network: none` is rejected.
  - Policy files and inline documents are validated and pinned with the queued run.

- **Runner capability negotiation**
  - Added `execute.Capabilities.Policy`, runner `Policy` capability, and queue lease filtering so policy jobs are only leased to policy-capable bridge runners.
  - Added repeatable runner `--policy <preset|file>` operator layers, requiring `--network bridge`.
  - Operator and job policy layers are both passed; Paca’s monotonic merge prevents repository policies from widening operator denies/default-deny.
  - Invalid/unsupported policies are refused rather than falling back to unrestricted NAT.

- **Paca executor**
  - Passes ordered `--policy` flags to `paca create`.
  - Materializes pinned policy documents into private temporary files and removes them after create.
  - Preserves existing `none` / `bridge` behavior when no policy is declared, and surfaces Paca policy load/validation errors.

- **Local runs**
  - `vole workflow run` accepts the same job policy declarations and repeatable `--policy` operator layers.
  - Logs active policy layers and references `paca network log <run>` / `network.jsonl`.

- **Run records and logs**
  - Pinned policy fields persist through workflows, queue rows, leases, runner validation, and execution.
  - Setup/step logs name active layers and decision-log reference without printing secret values.

- **Docs**
  - Updated `docs/workflows.md`, `docs/runner.md`, and regenerated `docs/cli.md`.
  - Documented syntax, capability scheduling, validation behavior, decision logs, and policy limits: L3/L4 IP/CIDR only, no DNS/SNI/HTTP host allowlists, does not restrict `--share`/`--publish`, and is not a VM-isolation substitute.

### Checks run
- `gofmt -l .` — clean
- `go vet ./...` — pass
- `git diff --check` — clean
- `go test ./ci ./ci/agent ./ci/execute/... ./ci/runs ./cmd/vole` — pass
- `go test ./server -run 'TestWorkflows|TestQueue|TestLease|TestSecret|TestRunner' -count=1` — pass
- `go test ./ci/... ./cmd/vole ./server/...` — all pass except `TestAdminCLIForwardsToRemote` in `server`, which fails with `git@127.0.0.1: Permission denied (publickey)` unrelated to these changes.
