---
title: "Show runner network and full guest capabilities on Admin → Runners"
state: merged
author: keenan
base: main
head: a90cb029f70703406646ee75b9769023695c60da
head_ref: runner-admin-capabilities
closes:
  - 01MAFWBF4DWJRZ82A02Y5Q4K6Q
created: 2026-12-22T22:01:27Z
merged_base: 9ac6b979c0caab3729415f6178b3bda9d14bc6dc
merged_head: a90cb029f70703406646ee75b9769023695c60da
merged_by: keenan
merged_at: 2026-12-22T22:24:39Z
---
The Admin → Runners table only recorded labels and guests after an idle lease, so a runner that took work immediately stayed as "any guest", and the runner's network mode, --repos filter, version, and host were not reported or shown. That made a Windows runner, a runner without --network bridge, a runner restricted to another repository, or a stale agent look healthy while waiting for jobs it could never take. The Windows deployment examples also passed --guest linux/amd64, restricting a Windows runner to Linux jobs.

This change:
- adds network mode, --repos filter, binary version, hostname, and host platform to runner presence (schema v7), session reads, and the Admin → Runners table;
- records labels, guests, repo filter, network, version, and host on every lease request before leasing or parking, and with the runner's initial ping;
- shows connected duration beside last seen so reconnecting runners are visible;
- sends capabilities in the runner's ping and keeps older runners compatible by preserving previously recorded values when fields are absent;
- shows all advertised guest pairs, bridge/none network mode, the repo filter (or "all allowed"), version, host, and connected duration in the table, with notes on what restricts leasing;
- corrects the Windows deployment examples to advertise both windows/amd64 and linux/amd64.

Verification: vole workflow check and go test ./... pass. vole workflow run verify was not run locally.
