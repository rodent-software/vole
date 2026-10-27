---
author: keenan
created: 2026-10-27T21:07:31Z
reply_to: ""
---
Plan for this P0 item, in the order I will land it:

1. **One writer.** New `internal/audit` package: a single canonical record
   `timestamp, action, actor, subject, detail`, every field escaped (`\t`,
   `\n`, `\r`, other C0 controls) in one place so a key comment, an LFS lock
   path, or an admin argument cannot forge a column. One `write(2)` per line so
   `O_APPEND` keeps concurrent writers whole, and `secure.OpenAppend` keeps the
   file at `0600` including on upgrade from `0644`. Errors are returned, never
   dropped.
2. **Every writer uses it.** `server/web/audit.go`, `forge/identity`,
   `forge/session`, `forge/access`, `server/hook`, `server/ssh/admin.go` and
   `core/lfs/lockstore.go` all render through it, with named actions instead of
   free-form lines. The log's column shape changes; the file is append-only, so
   old lines stay as they are and the CR body will say so.
3. **Fail closed for privileged changes, and fail before the change.**
   `identity.mutate` already has a chokepoint: the audit line moves inside the
   transaction, before `Commit`. The same for ACL writes, session create/revoke,
   admin commands, and the hook's admin overrides, where failing closed means
   rejecting the push. Over-recording is acceptable; under-recording is not, so
   no audit line is written after a mutation succeeds.
4. **Loud, not silent.** The paths that stay best-effort (anonymous web writes)
   emit a high-severity log line naming the action and the account.
5. **Startup check.** Opening an instance verifies the audit path is creatable,
   `0600`, owned by the service account, and actually appendable, and refuses to
   start otherwise.
6. **Regression tests per bullet**, each failing before its fix: field injection
   through key comments, lock paths, admin argv and repository names; `0600` on
   create and on upgrade; an unwritable sink makes an ACL and an account change
   fail with the database unchanged; concurrent appends keep whole lines.
7. **Docs**: configuration, operations (shipping off-host, what fail-closed
   means, and the manual recovery path), and the architecture trust model.

No configuration knob turns the audit log off or back to best-effort: an
override is exactly what an attacker with config access would set. Privileged
changes fail instead.
