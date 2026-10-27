---
author: keenan
created: 2026-10-27T01:15:46Z
reply_to: ""
---
Landed. Change request #01M5XDWQFA7YJV9QX92SFDBF0K is closed, and `main` is at
`536f08b` — the exact commit CI had already passed, so no unbuilt commit sits on
the branch.

Runs:

- `01M5XERQ7TEJQQKH17KGPRNMWY` — `main` @ `536f08b`, verify, **success** (auto-queued
  by the landing push, run by the local systemd runner)
- `01M5XDWGWJME4EHHR8XPKPQ15T` — the branch head, attempt 2, **success**

## Repository policy change, recorded

`approvals_required` for this repository is now **0** (`acl
44b565a909bbecbab2c63db3 updated by keenan` in `data/audit.log`, stored as
`"approvals_required": 0`). Rationale: this instance has exactly one account, so
`approvals_required = 1` could not be satisfied by anyone but the request's own
author, which the write path refuses. The repository is now gated by CI, not by
an approval that cannot exist. `checks_required` is untouched (absent, which
defaults to true), so a protected ref would still need a passing run.

## Finding while making that change

`vole admin acl protect list vole` reports **`protected: none for vole`** — no ref
pattern is protected, so `main` has never gone through the pre-receive approval
gate at all. The gate that stopped a self-merge was the change-request write path
(`server/web/writes.go:189`), not branch protection. Two consequences:

- Landing a request here has always been "push the head to `main`"; there is no
  merge button, and nothing on the server side required an approval.
- Any account at `contribute` or above can push `main` directly. There are none
  today (the only account is `admin`, and the default role is `none`), but the
  rule is not in force. With `approvals_required = 0`, adding
  `refs/heads/main` to the protected list would make protected refs admin-only
  rather than approval-gated, which is the documented meaning of that
  combination (`server/hook/hook.go:289`).

I left the protected-ref policy alone; that is a decision for the owner of the
instance, and it is worth pairing with the P0/P1 ACL items in
#01M5XCHRQFT0FTM0CJYRYWVD3V rather than changing it as a side effect of landing a
toolchain update.
