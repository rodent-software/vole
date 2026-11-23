---
title: "Leave packaging and signing to the release workflow"
state: merged
author: keenan
base: main
head: d29e041ab06c93ce8b83047c4daa3bec33eb1c5d
head_ref: verify-lean
created: 2026-11-23T01:28:44Z
merged_base: 6064a74550d5c9d86c5b899010dc9a5cc7ba5622
merged_head: 3ae0f57910a477f9fddcb2ccd282719e67a3eab6
merged_by: keenan
merged_at: 2026-11-23T01:44:31Z
---
Follow-up on the cost of the verify job (raised after #360/#361).

## What changes

Branch CI no longer builds the packages, writes the package repositories, or
signs anything. Those were `packages`, `signing key`, `sign packages`,
`package repositories`, `sign repositories`, `checksums`, and `verify
signatures`. Every push paid for the release path even when nothing near
packaging had changed, and `release.yaml` covers the same ground on the tag.

The release path is smoke-tested by hand instead: on a tagged checkout,
`vole workflow run release` builds in the release image, uploads nothing, and
signs only if `RELEASE_GPG_KEY` is available (it says so when it is not). That
is now written down in RELEASING.md.

What stays in verify is what a push can actually break: formatting, vet, build,
cross-compiled macOS binaries, licenses, vulnerabilities, the installer's
pinned key, the cloud-init deployment files, links, the generated CLI
reference, the docs build, and the race tests.

The verify image drops the tools only the removed steps used: `dpkg-dev`,
`createrepo-c`, `pacman-package-manager`, `makepkg`, `libarchive-tools`,
`zstd`, `rpm`, `rpm-common`. `gnupg` stays because `scripts/check-install.sh`
checks the release key's fingerprint against the committed key.

## Cost

A local `vole workflow run verify` on this tree is **2m37s** end to end. The
removed steps carried 15m, 10m, 10m, 10m and 5m timeouts on top of the package
builds.

## Verification

- `vole workflow check`
- `vole workflow run verify` — all 12 remaining steps pass, including the race
  test suite, the docs build and the CLI-reference diff.
- `gofmt -l .` prints nothing.

## Trade-off

A packaging, repository-metadata, or signing mistake now fails at the tag (or
in the manual release run), not on the push that introduced it. That is the
intent: the release is cut rarely, and the release workflow still re-runs tests
and `govulncheck` because a tag can point at a commit branch CI never saw.

This touches `.vole/workflows/verify.yaml` and `.vole/images/verify.yaml`, so
the branch CI for this request runs the new, short workflow — the run on this
head is the proof.
