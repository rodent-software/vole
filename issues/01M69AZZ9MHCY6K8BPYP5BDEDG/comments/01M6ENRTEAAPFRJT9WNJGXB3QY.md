---
author: keenan
created: 2026-11-02T17:44:01Z
reply_to: ""
---
Part 4 now has a design and a sub-issue: #154 (`01M6ENRK326CJ1TBCP0KYV4ZZ9`).

Decisions against the §4 checklist, so this item can be ticked:

- **A store — adopt.** ENCRYPTED at `data/secrets.db`, sealed with AES-256-GCM under `data/secrets.key`, repository scope only. Instance-wide secrets are deferred: they would need a second access model for one store.
- **Injection at job scope — adopt.** Step scope is rejected: a job is one container, so a value is either in the job or not. Step scope would hide the name, not the value.
- **Masking in logs — adopt,** best effort, on the runner before a chunk is uploaded, so `data/logs/` never holds a value.
- **Audit trail — adopt.** One line per delivery and per human read, naming the account, the run, the name, and the version.
- **No audience or protected-ref rule.** The approval gate already decides which code runs, so a second one would be a rule to keep in sync with the first. Approving a tip grants it the repository's secrets, and the docs will say so in those words.
- **Missing or oversized secrets** leave the variable unset and log one warning; the job still runs, so a workflow can have optional secrets. Required ones are `${NAME:?}` in the step.
- Still separate items here: expressions, step-level `env`, and the deploy-side protections in §5 (environments, approvals, OIDC).
