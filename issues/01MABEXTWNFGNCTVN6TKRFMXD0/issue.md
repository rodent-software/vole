---
title: "Show QR codes for passkey device enrollment links"
state: closed
author: keenan
created: 2026-12-21T04:49:30Z
labels:
  - web
assignees:
  - keenan
---
The "Add another device" result shows a one-time enrollment link as text with a copy button. On a phone, copying a URL from a desktop is awkward; a QR code lets the phone camera open the existing enrollment link directly.

Scope:
- Render the enrollment link from Account > Add another device as a scannable QR code beside the link.
- Keep the link copyable as a fallback, and show a short "Scan with your phone camera" hint.
- Add an optional `vole passkey enroll --qr` terminal QR for the same link.
- Reuse the existing 15-minute single-use enrollment link and token-in-fragment flow; do not send the token to an external QR service or change the security model.
- Add tests for QR rendering and CLI output.
