---
title: "Enroll a new passkey from another device or SSH key"
state: closed
author: keenan
created: 2026-12-21T01:47:56Z
labels:
  - web
assignees:
  - keenan
---
A user with a passkey that is not synced cannot add a passkey on a new machine without first getting a browser session there. The Account page can only register the device already signed in, the SSH key cannot mint browser credentials, and the only out-of-band path is an instance admin issuing an invite. A signed-in browser or an SSH key should be able to authorize adding a passkey to another device.

Scope:
- Let a signed-in account issue a short-lived, single-use enrollment link for adding a passkey on another device, after re-verifying with an existing passkey.
- Let an account authorize the same enrollment link over SSH with its normal account key through a user-facing CLI command, refusing bots and per-run workflow credentials.
- Redeem the link on the new device by creating a discoverable, user-verified passkey for the existing account and signing in, without removing existing passkeys.
- Keep the admin-issued enrollment link as the fallback when no existing credential is reachable.
- Audit link creation and redemption, rate-limit them, and show clear expiry/reuse messages.
- Update the account UI, login/new-device copy, CLI reference, and docs; cover the flow with tests.

Acceptance:
- A signed-in user can go to Account, re-verify with a passkey, and get a one-time link for another device.
- A user with an SSH key can run a CLI command to get the same one-time link without admin rights.
- Opening the link on a new device creates and labels a passkey, signs that device in, and leaves existing passkeys intact.
- Expired, reused, wrong-account, bot, and workflow-credential attempts are refused.
- Existing admin invite and login flows continue to work.
