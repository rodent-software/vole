---
title: "Simplify stable installation"
state: merged
author: keenan
base: main
head: 1b1571bb64dc9bec50d6ec1bfbd15ad418927ba4
head_ref: simplify-stable-install
closes:
  - 01M7XDJY82J9SE5AJ4KMDHWGYD
created: 2026-11-20T21:27:02Z
merged_base: fbdb3818bc53560d022234c741c539e59c82bc41
merged_head: 1b1571bb64dc9bec50d6ec1bfbd15ad418927ba4
merged_by: keenan
merged_at: 2026-11-20T21:52:29Z
---
Make the stable package repositories the primary installation path for apt, dnf, and pacman. Use the stable release page and channel for package-file and standalone-binary downloads, move signing/checksum/pinning detail into the package reference, and point README readers at https://vole.rodent.software instead of raw Markdown. Existing-machine server and runner instructions now reuse the shared apt path.

Testing the live packages also exposed a post-install failure: /etc/vole/vole.toml was root-only while initialization and the service run as vole. Ship it with mode 0644 and add a deployment-check regression assertion.

Verification:
- ./vole workflow check
- ./vole workflow run verify
- Built and installed the .deb, RPM, and Arch packages in fresh Debian 13, Fedora 44, and Arch containers; vole version and service-account admin reads passed.
- Downloaded the stable standalone binary and verified its signed checksum list and SHA-256 checksum.
- Verified the deployed README destinations and configuration fragment, strict MkDocs rendering, and generated deep links.
