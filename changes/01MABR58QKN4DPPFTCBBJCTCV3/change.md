---
title: "Refine account profile and credential management"
state: merged
author: keenan
base: main
head: aa7e005bbb916e1031b2a67f0e34fd673bbe6f18
head_ref: account-edit-followup
closes:
  - 01MABR4P2GY5C49XW03KS8XCT4
created: 2026-12-21T07:30:50Z
merged_base: 5ab8ceb9c93378d5dbad8e35e389529b4b31b05b
merged_head: aa7e005bbb916e1031b2a67f0e34fd673bbe6f18
merged_by: keenan
merged_at: 2026-12-21T07:32:31Z
---
This follow-up reworks the Account Profile and Security tabs.

- Removes the Appearance tab, appearance.js, data-font-scale, --font-scale, and the CSS calc multipliers; the type scale is now fixed and docs no longer describe the text-size preset.
- Replaces the bio textarea with the shared Markdown Write/Preview editor. A new POST /-/account/bio/preview endpoint renders through the same goldmark/bluemonday path and mention linker as the profile, and bio validation failures re-render the Profile tab with the submitted text.
- Merges SSH keys and passkeys into one Credentials table with type, inline-editable label, shortened identifier plus copy, created, last used, and remove actions. SSH keys gain created/last_used columns via a migration; AddKeyWithLabel and RenameKey store editable labels, UpdateKeyLastUsed runs on authenticated SSH handshakes, and the account page reads fresh key rows. Passkey and SSH key label errors keep the inline editor open with the submitted value.
- Replaces the separate add forms with a single Add credential button opening a modal that offers Public SSH key, Passkey, or Device Link forms.
- Replaces the large Rename button with in-place label editing for both credential kinds.
- The Profile tab now shows username, status, join date, and instance role as disabled form fields beside the bio, and the Account page subtitle is a short description instead of repeating those details.

Docs and tests cover the removed appearance preference, key labels/timestamps and migration, label validation, single credentials table/modal, bio preview, and profile fields.

Verification: go test ./... -count=1; go vet ./...; go run ./cmd/vole workflow check; node --check server/web/static/app.js server/web/static/auth.js
