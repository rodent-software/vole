---
author: keenan
created: 2026-11-03T01:28:23Z
reply_to: ""
---
Decisions recorded, and slice 1 is in review.

- **Kind and invariants:** #166 (`01M6FG8Q1WNC75N7AWBPEX8GER`). A bot has no
  browser sign-in, cannot hold instance admin, is marked in the directory and on its
  profile, and `account create --bot` creates it with the repository role the admin
  chooses. Existing accounts read as people after the migration.
- **Roles are the grant**, as decided: no bot-specific CI rule, no secrets rule, no
  branch namespace. A `contribute` bot pushes `refs/heads/contrib/<name>/` and its CI
  waits for a maintainer to allow the tip; a `maintain` bot pushes shared branches,
  runs CI immediately, receives the secrets its workflows declare, and can approve.
  The docs say so in those words, including that granting the role is the trust
  decision.
- **Credential:** per-run keypair, as decided. Slice 2.

One consequence worth stating before slice 2 lands: with `contribute`, "Allow CI" is
per exact tip, so an agent that pushes a fixup after every review comment needs
either `maintain` or a person clicking **Allow CI** each time. That is the intended
cost of the role, not a bug — but it decides which role a `contribute`-level agent
is actually usable with.

Slice 1 changes no push rule and no permission, so it can land on its own.
