---
title: "Sign release packages and repository metadata"
state: merged
author: keenan
base: main
head: 9a561940442ab0e78fb7ea0f3dfcc3444334c447
head_ref: release/sign-artifacts
closes:
  - 01M7R3T8991225YWK3SP88NS99
created: 2026-11-18T22:06:27Z
merged_base: 58ac37e09659ddf240a40229ca02ece02c7b1aca
merged_head: 9a561940442ab0e78fb7ea0f3dfcc3444334c447
merged_by: keenan
merged_at: 2026-11-19T16:47:05Z
---
## What this changes

Releases are now signed, and the install documentation verifies the signature
instead of asking clients to trust the host.

- **RPMs** are signed in place before the yum repository is built, so the
  repodata checksums and sizes describe the signed bytes. Dnf checks each
  package with `gpgcheck=1`.
- **Apt metadata** is signed as `InRelease` and `Release.gpg`. Apt verifies the
  `Release` file and the hashes it carries for every `.deb`. Individual `.deb`
  files are not signed: dpkg does not check such a signature, so it would be a
  check nobody performs.
- **Yum metadata** is signed as `repodata/repomd.xml.asc`; dnf verifies it with
  `repo_gpgcheck=1`.
- **`SHA256SUMS`** gets a detached `SHA256SUMS.asc`, so a direct package or
  binary download can be authenticated without the repository.
- The public key is exported to `apt/vole.gpg`, `yum/RPM-GPG-KEY-vole`, and
  `vole-release-key.asc`, with its fingerprint in
  `vole-release-key.fingerprint` and committed at
  `packaging/keys/vole-release.asc`.

`scripts/sign-release.py` imports the armored private key into a temporary
GnuPG home, signs, verifies its own output, exports the public key, and removes
the key material. It refuses to run if the secret's fingerprint does not match
the committed public key.

Signatures use the tag commit time (`--faked-system-time`, and for `rpmsign`
the `%_gpg_sign_cmd_extra_args` macro) instead of the build clock. GnuPG refuses
a time before the key existed, so the value is `max(tag commit, key creation)`.
Rebuilding one tag with the same key is byte-identical; a rotation changes the
signature, which is expected.

The release job declares `secrets: [RELEASE_GPG_KEY]`. A pushed tag without the
secret fails before publishing. A local run without it still checks the build
and says the tree is unsigned. The verify workflow generates a throwaway key,
signs the one-architecture build, and verifies the signatures with the exported
public key on every push.

## Before the first tagged release

The branch cannot create the key; that is a custody decision:

1. Create the key with the recipe in `RELEASING.md` (RSA 4096, signing-only,
   five-year expiry, no passphrase), keep an offline copy of the private key,
   and store it as the repository secret:
   `vole secret set vole RELEASE_GPG_KEY < vole-release.private.asc`.
2. Commit the public half as `packaging/keys/vole-release.asc` in the same
   change that stores the secret. The signing script compares the two.

Until both are done, a pushed tag fails at the signing step by design. The
installation docs reference the committed key, so it should land before the
first release on the `stable` channel.

## Verification

- `./vole workflow check`; `python3 scripts/check-links.py`; the strict MkDocs
  build.
- Full `./vole workflow run verify`, including the new key-generation, signing,
  and signature-verification steps.
- `./vole workflow run release` on a temporary local tag (deleted afterwards,
  nothing published): the build succeeds and the signing steps explain that the
  tree is unsigned because the secret is absent.
- Against a signed tree served over HTTP, with a throwaway RSA key:
  - Debian bookworm: `apt-get update` verified `InRelease`, and
    `apt-get install --download-only vole` resolved and downloaded the package.
  - Rocky 9: `rpm --import`, `repo_gpgcheck=1`, `gpgcheck=1`,
    `dnf makecache`, and `dnf install --download-only vole` verified both the
    metadata and the package.
  - Tampering with `Packages.gz` made apt fail with a hash mismatch; appending a
    byte to `repomd.xml` made dnf fail with `Bad GPG signature`.
  - Signing the same tree twice produced identical hashes for every file,
    including `InRelease`, `repomd.xml.asc`, the signed RPMs, and
    `SHA256SUMS.asc`.
- `gpgv` verified `InRelease`, `Release.gpg`, `repomd.xml.asc`, and
  `SHA256SUMS.asc` using only the exported public key, and `rpm --checksig`
  verified the RPMs.

## Notes

- The key has no passphrase. The instance secret is the only protection a build
  job can use, and a passphrase in the same instance would be delivered to the
  same job; it would only help an offline copy, which should be protected
  directly. This is documented in `RELEASING.md`.
- Signing adds `gnupg` and `rpm` to both workflow images.
