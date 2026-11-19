---
title: "Sign release artifacts and package repository metadata"
state: closed
author: keenan
created: 2026-11-18T19:58:20Z
labels:
  - build
  - security
  - supply-chain
assignees:
  - keenan
---
## Problem

Vole publishes packages, package repositories, and checksums without signing
any of them. The install documentation therefore asks Debian and Ubuntu users
to trust the channel host with `[trusted=yes]` and Fedora, RHEL, and Rocky
users to set `gpgcheck=0` and `repo_gpgcheck=0`. TLS protects the transport and
the `Release`/`repomd.xml` checksums detect corruption, but a compromised
channel or mirror can serve different packages that every client accepts.

## Proposal

Add a release signing key and use it in the release workflow:

- sign the `.deb` and `.rpm` packages before they are copied into the repository
  and before `SHA256SUMS` is written;
- sign the apt metadata (`InRelease`, or `Release` plus `Release.gpg`) and the
  RPM metadata (`repomd.xml.asc`), so apt and dnf can verify the repository
  itself;
- publish the public key in the repository and on the release page;
- document `signed-by=` for apt and `gpgcheck=1`/`repo_gpgcheck=1` for dnf, and
  keep the unsigned instructions as a fallback;
- pin the signature time to the tag commit (`SOURCE_DATE_EPOCH`) so a rebuild
  reproduces the same bytes where the signing tool allows it.

The private key belongs in an instance secret declared by the release job. The
key's custody, lifetime, and revocation procedure need to be decided before it
is created; this issue does not create or store one.

## Acceptance criteria

- A published release verifies with the documented public key on Debian,
  Ubuntu, Fedora, RHEL, and Rocky, for `amd64`/`x86_64` and `arm64`/`aarch64`.
- `apt update` and `dnf makecache` succeed with signature checking enabled.
- `SHA256SUMS` covers the signed packages and signed repository metadata.
- The unsigned instructions remain documented for mirrors that do not carry the
  key.
- No secret or private key appears in an artifact, workflow log, commit, or
  release note.
