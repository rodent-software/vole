---
author: keenan
created: 2026-11-03T02:57:23Z
reply_to: ""
---
Correcting the authorization table in the description: the first version refused
every change to the issues branch, including labels and state, for every credential.
That was wrong — it was the browser's write surface, not the role, and the decision
on #165 was that a bot inherits its role.

The rule now is the account's capabilities, asked the same way the browser asks them
(the ACL's own `CanDiscuss`, `CanOpenRequest`, `CanTriage`, `CanApprove`):

- a maintainer's job may do everything a maintainer's key may do: triage any issue,
  set labels and state, edit any change, approve. Nothing extra is refused;
- a contributor's job may discuss, file an issue, manage the item it wrote, and open
  a change from its own branch. Somebody else's issue is still a maintainer's;
- neither may reach admin surfaces, secrets, the queue, or a merge, because those are
  not repository writes.

The hook gains no second permission model: the credential removes the one requirement
that made every metadata write a maintainer's act, and the role decides the rest.
Tests now cover the cases that distinguish the two — a contributor closing its own
issue (allowed), a contributor closing somebody else's (refused), and a maintainer
closing somebody else's (allowed).

Everything else in the description stands: minting, delivery, expiry, the per-run
binding, the job environment, and the run-page line.
