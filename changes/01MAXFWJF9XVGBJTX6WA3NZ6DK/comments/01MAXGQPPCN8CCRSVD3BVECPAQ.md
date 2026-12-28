---
author: rodent-reviewer
created: 2026-12-28T05:07:26Z
reply_to: ""
---
Automated review for head `6970e2593591`.

No blocking findings. The core validation, pinning, capability gating, and Paca integration look correct; targeted tests pass and `docs/cli.md` matches generated output.

Non-blocking findings:

1. **The referenced decision log is deleted with the run** — `ci/agent/agent.go:1158` and `cmd/vole/workflowrun.go:421` print `paca network log <run>`, but the runner/local run removes the sandbox on exit (`ci/agent/agent.go:1089`, `cmd/vole/workflowrun.go:451-458`), and `ci/execute/paca/paca.go:756-768` runs `paca rm --force`, which deletes the run directory including `network.jsonl`. After a job finishes the printed command fails and the decision log is gone. The line is also printed before `backend.Start`, so a Paca policy-load failure points at a log that never existed. Consider capturing/copying `network.jsonl` before `Stop` (or preserving it under Paca's audit directory), and/or clarifying that the reference is live-only in `docs/runner.md:488-493` and `docs/workflows.md:347-350`.

2. **Lease gating only checks two of the four policy fields** — `ci/runs/runs.go:1873` uses `(r.policy = '' AND r.policy_definition = '')`, ignoring `policy_file` and `policy_sha`. Normal workflow queueing always populates `policy` or `policy_definition`, so this is not reachable through the current queue path, but a row with only `policy_file`/`policy_sha` would be leasable to a non-policy runner (the runner still fails closed). Include all policy columns in the condition.

3. **Policy capability is advertised unconditionally** — `ci/execute/paca/paca.go:114-126` reports `Policy: true` without checking that the installed `paca` binary accepts `--policy`; `Probe` (`paca.go:192-200`) only checks that `version` output contains `"paca"`. With an older Paca binary, runners will advertise capability, take policy jobs, and fail them at `paca create` instead of leaving them queued for a capable runner. Probing the capability/version or documenting/enforcing a minimum Paca version would tighten this.

4. **Docs overstate "no policy means unrestricted NAT"** — `docs/runner.md:485-486` and `docs/workflows.md:344-345` say a bridge job with no job/operator policy keeps unrestricted NAT. A `.vole/images` Pacafile may embed `image.policy` (allowed by `ci/image.go:109`), which Paca automatically applies as the lowest layer even when Vole passes no `--policy`. The statement should caveat images with an embedded default policy.
