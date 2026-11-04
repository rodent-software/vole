---
author: keenan
created: 2026-11-04T20:46:02Z
reply_to: ""
---
**Decision: environments, protection rules, and deploy approvals are rejected as a
non-goal, not deferred.**

The code-approval gate already decides what may land, and a tag is pushed by a
maintainer. A second human gate at deploy time would mostly repeat that decision,
and a gate that repeats a decision is the one people learn to click through.

The accepted tradeoff is explicit:

- repository secrets stay repository-scoped. Any job an approved tip can queue may
  read the values it declares; there is no environment-scoped secret store.
- a tag publishes automatically once it is pushed. The maintainer who can push a tag
  is the deploy approver.
- an automated account with `maintain` can tag or dispatch a deploy without a second
  person. The account's role is the limit.

Revisit this if production-only credentials arrive, or if deploys start from
schedules, manual dispatch, or bot events where no change request names the commit
being deployed. At that point the useful design is environment-scoped secrets plus a
gate on the run, not a second review of the diff.

That removes the last adopted item from this tracker. Everything else is either done
or has a recorded decision in the comments above. The repository's `verify` and
`release` workflows still rely on the runner's `--container-network` flag instead of
declaring `network: bridge`; that is workflow hygiene, not a format gap, and it is
being handled as its own change.

Closing this as the decision log. Reopen it if a deferred item gets a concrete
workflow that cannot be written.
