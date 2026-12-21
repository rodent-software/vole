---
title: "Add device enrollment links for new passkeys"
state: merged
author: keenan
base: main
head: 5c356a07118e3254949edb84ac4d62e04a5829ba
head_ref: device-enrollment-links
closes:
  - 01MAB4HCDEXBVH2HDHS6K4E1MD
created: 2026-12-21T01:52:22Z
merged_base: 7856d3bbe85e502ec8f99fde63595cc6a17d7363
merged_head: 5c356a07118e3254949edb84ac4d62e04a5829ba
merged_by: keenan
merged_at: 2026-12-21T04:58:48Z
---
A user whose passkey is not synced cannot add a passkey on a new machine without first getting a browser session there. The Account page only registers the current device, SSH keys could not mint browser credentials, and the only out-of-band path was an admin-issued invite.

Summary:
- Add **Account → Add another device**: a signed-in account re-verifies with an existing passkey (user verification required), then gets a short-lived, single-use enrollment link for another device. The link is displayed with a copy button and expiry.
- Add `vole passkey enroll [--remote <name>]` over SSH so an ordinary account key can authorize the same device link without admin rights. Bot accounts and per-run workflow credentials are refused.
- Self-service links expire after 15 minutes and supersede any earlier unused link; admin invites keep their 72-hour lifetime. Link creation is rate-limited per address and account in the browser, and audited through the identity store.
- The enrollment page accepts an optional passkey label, shows the account name once the token resolves, attaches the new credential to the same account, signs the new device in, and leaves existing passkeys valid.
- Update the login page, Account UI, CLI help/reference, accounts docs, and the open-source and private-teams guides.

Verification:
- `go test ./...` passed.
- `go vet ./...` passed.
- `node --check server/web/static/auth.js`, `git diff --check`, `scripts/check-links.py`, and `scripts/check-deploy.py` passed.
- `vole workflow check` passed using a binary built from the branch.

Closes #542.
