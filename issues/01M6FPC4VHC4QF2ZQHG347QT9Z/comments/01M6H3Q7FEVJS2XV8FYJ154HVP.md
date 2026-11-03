---
author: keenan
created: 2026-11-03T16:26:18Z
reply_to: ""
---
Resolved by #169 (01M6FPCRK84W6FTW0EKSDQN4VB), merged into `main` as 7e0b595. That
request said "Part of #168" and carried no `closes:` link, so landing it did not close
this issue.

The push boundary now asks the ACL the same questions the browser's forms ask, for
every session rather than only for run credentials:

- `CanDiscuss` files an issue or adds a comment.
- `CanTriage` manages somebody else's item.
- `CanOpenRequest` opens a change from the account's own branch.
- `CanApprove` writes an approval, and still not for the approver's own change.

A contributor's new file must name that account as its author, creating the issues
branch still needs a maintainer, and changing or removing an item is still its author's
(or an admin's, audited). CONTRIBUTING and the guides no longer send contributors to the
browser; both transports are one authorization model.

All acceptance criteria are covered by `server/hook/scope_test.go` (contributor key
commenting, filing, managing its own issue, opening its own change; refused on another
account's issue, another branch, an approval, and a first push that would create the
branch).
