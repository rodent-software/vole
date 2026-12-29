---
title: "ci: use Paca egress network policy in workflows"
state: closed
author: keenan
created: 2026-12-18T23:09:11Z
labels:
  - ci
  - security
assignees:
  - rodent-coder
---
Paca now has host-enforced L3/L4 egress network policy (`--network nat --policy
<preset-or-file>`, layered policy sources, `closed`/`open` presets, and
`network.jsonl` per-flow decisions). Vole workflows only expose `network: none`
or `network: bridge`, and the Paca executor passes only `--network`; there is no
way to require an egress policy for a job.

A job that needs network — for example a coding agent calling a model API — gets
unrestricted NAT egress to anything the runner can reach. Internal services and
the instance itself are then reachable from repository code.

## Work

- Decide the workflow/runner syntax for egress policy: per-job policy file or
  preset reference, runner default policy, and whether admin policy can layer
  with repository policy.
- Extend runner capability negotiation so a job that requires a policy is only
  leased to a runner that can enforce it, and never falls back to unrestricted
  NAT when the policy is unsupported or invalid.
- Pass the policy to Paca in `ci/execute/paca` for job execution, and decide
  whether local `vole workflow run` accepts and enforces the same declaration.
- Surface policy load/validation errors and a reference to the decision log in
  the run record or step log without leaking secret values.
- Keep the trust boundary explicit in docs: Paca policy is L3/L4 IP/CIDR
  filtering (no DNS/SNI/HTTP host allowlists), does not restrict `--share` or
  `--publish`, and does not replace VM isolation.

## Acceptance

- A workflow can declare a default-deny egress policy with explicit IP/CIDR
  allow rules, and the runner passes it to Paca with `--policy`.
- Existing jobs without a policy keep their current `none`/`bridge` behavior.
- A job whose policy is invalid or unsupported fails validation or remains
  unleased with a clear reason rather than running with unrestricted egress.
- Fake-Paca tests assert the new flags and failure paths, and
  `docs/workflows.md` and `docs/runner.md` document the syntax, limits, and
  trust implications.
