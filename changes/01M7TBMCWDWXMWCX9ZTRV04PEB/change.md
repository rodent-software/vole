---
title: "Add the release signing public key"
state: merged
author: keenan
base: main
head: fd86ba8724bebdec0a15ef19141138de8d3d79b4
head_ref: release/public-key
created: 2026-11-19T16:53:26Z
merged_base: 9a561940442ab0e78fb7ea0f3dfcc3444334c447
merged_head: fd86ba8724bebdec0a15ef19141138de8d3d79b4
merged_by: keenan
merged_at: 2026-11-19T18:48:07Z
---
## What this changes

Commits the public half of the release signing key at
`packaging/keys/vole-release.asc`.

- Fingerprint: `01A6F610DBD731DD3C2321C52D74BC712CE88523`
- UID: `Vole Release <release@rodent.software>`
- RSA 4096, signing/certifying primary key, expires 2031-11-19, no subkeys

The private half is already stored as the `RELEASE_GPG_KEY` repository secret.
I compared the secret's fingerprint with this file without printing the key; they
match. `scripts/sign-release.py` refuses to sign if this committed key is
missing or does not match the secret, so the file is what lets a client compare
the key served by the release channel against a second, Git-based copy.

This completes the key setup required before the first tagged release; no code
changes.

## Verification

- Exported the secret into a temporary GnuPG home and compared fingerprints:
  `01A6F610DBD731DD3C2321C52D74BC712CE88523`, matching this file.
- Signed a throwaway 9.9.9 tree with the stored secret: RPMs, `InRelease`,
  `Release.gpg`, `repomd.xml.asc`, and `SHA256SUMS.asc` all verify with `gpgv`
  and `rpm --checksig` using only the public key.
- Debian `apt-get update` and `dnf makecache`/install against that tree with
  `gpgcheck=1 repo_gpgcheck=1` succeeded with the real key.
- `./vole workflow run release` on a temporary local tag (deleted, nothing
  published) signed both architectures and the metadata with the real secret,
  and passed the committed-key check.

Reference: #325 (merged) and #323 (closed).
