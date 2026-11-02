---
author: keenan
created: 2026-11-02T22:26:44Z
reply_to: ""
---
In review as #160 (`01M6F5WFDH4SCB080WJGNR0K2Z`). The push run and the combined
result both pass, and the review covers the format, the queue match, the runner,
the local run, the UI, and the docs. One item from the checklist is deliberately
not in it:

- [ ] `verify` and `release` declare `network: bridge`.

The instance validates a pushed workflow with the binary it is running, and that
binary predates the field, so a commit that adds `network: bridge` to either file
is rejected by pre-receive until the instance runs this build. That is the upgrade
step, not a design question: rebuild, restart `vole.service` and
`vole-runner.service`, then a second small change adds the two declarations and
flips the README sentence back.

Everything else on the list is in #160:

- `network:` validated at push (`ci/workflow.go`), any other value naming the field.
- The request pinned with the run and matched at the lease, so a `bridge` job waits
  for a capable runner and is never handed to a closed one.
- The runner applies the job's request, so a bridge runner withholds the network from
  a job that asked for none, and refuses a bridge job it cannot provide.
- `vole workflow run` applies the same rule and names `--container-network` when it
  cannot.
- The workflows page, the run page, and the runner's log line say what was asked for
  and what ran.
- Docs: the field table and a `network` section in the reference, the guide, and the
  runner page, including the removal of the two claims that a job could already ask.
