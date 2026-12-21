---
title: "Show QR codes for device enrollment links"
state: merged
author: keenan
base: main
head: dbc53975af534a80959e400076690ec85cd35e44
head_ref: device-enrollment-qr
closes:
  - 01MABEXTWNFGNCTVN6TKRFMXD0
created: 2026-12-21T04:52:07Z
merged_base: 5c356a07118e3254949edb84ac4d62e04a5829ba
merged_head: dbc53975af534a80959e400076690ec85cd35e44
merged_by: keenan
merged_at: 2026-12-21T04:59:14Z
---
The Account page's "Add another device" result only showed the one-time enrollment link as text. Scanning a QR code is the natural way to move that link to a phone without copying a URL across devices.

Summary:
- Encode the enrollment link locally as a PNG data URL in the `DeviceLinkFinish` response, using `rsc.io/qr` (BSD-3-Clause, already allowed by `licenses.toml`).
- Show the QR code on the Account page beside the link and copy button, with a "Scan with your phone camera" hint; hide the QR around narrow viewports and keep the link as the fallback.
- Return the link even if QR rendering ever fails, rather than losing a freshly minted token.
- Add `vole passkey enroll --qr` to print a scannable black-on-white terminal QR code after the enrollment link and expiry.
- Add focused tests for PNG data URL validity, terminal QR geometry/quiet zone, payload shape, and CLI output. Update the account docs, guides, and regenerated CLI reference.
- The token still stays in the URL fragment; QR encoding is local and never calls a third-party service.

Stacked on #543 (`device-enrollment-links`); retarget this request to `main` after #543 lands.

Verification:
- `go test ./...` passed.
- `go vet ./...` passed.
- `node --check server/web/static/auth.js`, `git diff --check`, `scripts/check-links.py`, and `scripts/check-deploy.py` passed.
- Rebuilt `docs/cli.md` and compared it with `vole help --markdown`.
- `vole workflow check` passed.

Closes #544.
