---
title: "Improve sign-in and open-enrollment onboarding"
state: merged
author: keenan
base: main
head: 7856d3bbe85e502ec8f99fde63595cc6a17d7363
head_ref: improve-auth-onboarding
closes:
  - 01MAB3DRG5QHQJD0V56KCQ0GJG
created: 2026-12-21T01:33:35Z
merged_base: f7b5f921dc62873fd85f90c37914147810f48bc3
merged_head: 7856d3bbe85e502ec8f99fde63595cc6a17d7363
merged_by: keenan
merged_at: 2026-12-21T01:43:12Z
---
Improve the first-run experience for open enrollment.

Summary:
- Sign-in no longer requires an account name, so discoverable passkeys can start immediately. The name field remains as an optional fallback, and WebAuthn errors get user-facing messages.
- Registration is now two steps: choose and validate the permanent account name, then see passkey guidance before creating the passkey. The page explains what the configured `open_registration_role` grants and previews the contributor branch namespace.
- Successful self-registration redirects to a new `/-/welcome` page that prompts for an SSH key with a direct link to the account SSH key form, and explains that the browser session and SSH key are separate credentials.
- Added route, template, CSS, and tests; updated the open-source and accounts docs.

Verification:
- `go test ./...` passed.
- `go vet ./server/web ./server`, `node --check server/web/static/auth.js`, `scripts/check-links.py`, and `scripts/check-deploy.py` passed.
- `vole workflow check` passed using a binary built from the current checkout (the installed `/usr/local/bin/vole` predates guest-slug workflow validation).
- `vole workflow run verify` was started but the guest image setup was aborted locally; it should run in CI.

Closes #540.
