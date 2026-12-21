---
title: "Polish the Add credential dialog"
state: merged
author: keenan
base: main
head: df2ed53d7a14b902d5c3adc45c00655beedc9f59
head_ref: account-credential-modal-ui
closes:
  - 01MACRM25DJEWPEPM43AVBXGK3
created: 2026-12-21T16:58:28Z
merged_base: aa7e005bbb916e1031b2a67f0e34fd673bbe6f18
merged_head: df2ed53d7a14b902d5c3adc45c00655beedc9f59
merged_by: keenan
merged_at: 2026-12-21T17:03:49Z
---
Reworks the Add credential modal after inspecting it in desktop and mobile views.

- Moves the step title, Back control, and close button into one dialog header and removes the duplicated panel heading and loose back row. The dialog has a fixed top position, a scrollable body, and a consistent footer.
- Choice cards gain a subtitle, chevron, disabled styling, and a clearer unavailable notice. The intro is shortened.
- SSH key, passkey, and device link forms now share one field/label/helper/footer layout without inconsistent nested cards. The SSH key textarea is monospace with spellcheck/autocomplete disabled, label fields clarify that they are optional, and empty error paragraphs no longer leave gaps.
- Device link results live in their own result box with a ready/expiry header, QR code retained on narrow screens, a monospace link with full-value title, and Copy link focused after success. Once a link is created, Cancel/Create are replaced by Done; closing the dialog clears the link and restores the initial state.
- Server-side SSH key validation errors auto-open the SSH panel without a duplicate page-level banner and map the raw parser diagnostic to a clear .pub-file instruction.
- Dialogs clear browser ceremony errors when switching panels, focus the chosen field or previous choice on Back, and restore focus cleanly.

Verification: go test ./... -count=1; go vet ./...; go run ./cmd/vole workflow check; node --check server/web/static/app.js server/web/static/auth.js. Also checked desktop/mobile screenshots and the mocked device-link success/reset flow in Chromium.
