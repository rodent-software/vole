---
author: keenan
created: 2026-11-26T17:08:39Z
reply_to: ""
---
The tap repository now exists on the forge at `homebrew-tap` (public) with a
working formula, verified against Homebrew on this Mac.

**What is in `main`:**

- `Formula/vole.rb` — `brew audit vole` and `brew style vole` are both clean.
  Per-architecture `url`/`sha256` from the release's own `SHA256SUMS`, a
  `bin.install`, a `service` block (LaunchAgent running `vole serve`), a
  `livecheck`, `depends_on "git"`, and a `test` block. Version `0.2.0`, the next
  release that will carry the darwin binaries.
- `scripts/autobump.sh` — reads a release's `SHA256SUMS`, downloads each darwin
  asset, and rewrites the version and both checksums. It refuses to write a
  checksum that does not match the downloaded asset (verified both the happy path
  and the mismatch path on a local mock release).
- `README.md` — install, service, and bump instructions.

**Still to do (the remaining scope here):**

- The version/checksums are placeholders for `0.2.0`, whose binaries are not
  published yet (the stable channel is still `v0.1.0-rc3`, which has no darwin
  binaries). The first real `brew install` requires running `scripts/autobump.sh`
  after v0.2.0 publishes, then committing.
- A LaunchDaemon variant and the service-account story (`_vole`) are not yet
  written; only the LaunchAgent `service` block exists so far.
