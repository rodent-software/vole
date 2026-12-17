---
title: "Add SSH keys from the web admin account page"
state: merged
author: keenan
base: main
head: b77fd3c4ba62ca852b7a01186576bd54cf924660
head_ref: admin-add-ssh-key
closes:
  - 01MA2QQNT6RBC7YT9MFVCG1BCZ
created: 2026-12-17T19:32:14Z
merged_base: 035e7ce8170f466de80e93cd6bebd33f41b24e8d
merged_head: 2a8b76b1bf2f8ea5054e362bb55771cb6e11d45a
merged_by: keenan
merged_at: 2026-12-17T20:49:34Z
---
The web admin account page lists SSH keys and lets an admin remove them, but offered no way to attach a new key to an existing account. Admins had to drop back to `vole admin account add-key` over SSH, which is awkward for bots without browser sign-in.

This adds `POST /-/users/{name}/keys` behind the existing instance-admin, CSRF, and form checks. The account page now shows an **Add public key** form beside the key list; success redirects back to the account page, and validation errors render there with a 400. The handler calls `Identity.AddKey` with the acting admin as the audit actor, so it shares the CLI's key parsing, duplicate/cross-account rejection, and `identity.add-key` audit record.

Tests cover the form, successful addition, duplicate key, another account's key, malformed and empty input, and non-admin rejection. Grouped with the account management page, `server/admin_users_test.go`.

Verification:
- `gofmt -l .`
- `CGO_ENABLED=0 go vet ./...`
- `CGO_ENABLED=0 go build ./...`
- `CGO_ENABLED=1 go test -race -count=1 ./server ./server/web`
- `vole workflow check`
- `python3 scripts/check-links.py`

Not run: `vole workflow run verify` (Paca not used for this run) and `vale .` (Vale unavailable locally).
