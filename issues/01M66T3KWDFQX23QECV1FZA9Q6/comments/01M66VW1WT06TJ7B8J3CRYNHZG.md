---
author: keenan
created: 2026-10-30T16:56:43Z
reply_to: ""
---
Implemented on `sbom-per-release`. Two notes from doing it.

**The acceptance line about naming the linked SQLite version does not hold as
written**, and I did not fix it by bending the build. CycloneDX analysis of a Go
application reads the module graph, so it names `github.com/mattn/go-sqlite3`
v1.14.52 — the binding — and cannot see the `libsqlite3-0` version the package
depends on. Getting the library version into the same file needs a second
component injected into the JSON: either `python3` in the release image plus a
bespoke post-processor, or `cyclonedx-cli merge` as another pinned tool. Both are
more machinery than the fact is worth, because the packages already declare
`Depends: libsqlite3-0` and `dpkg -s vole` / `rpm -q --requires vole` answer it
authoritatively for the installed system.

So the rule the section now states is: the SBOM covers the Go build; the system
library comes from the package. If you want the library in the BOM anyway, say so
and I will add the merge step rather than leave this as a silent narrowing.

**Two acceptance lines are evidenced rather than assumed:**

- Reproducibility: the same tag, run twice, is byte-identical. The only field the
  tool takes from the clock is `metadata.timestamp`; the step rewrites it from
  `SOURCE_DATE_EPOCH` (the tag's commit time) and then fails if the rewrite did
  not land, so a silent no-op cannot ship the build clock.
- One file for both architectures: `go list -deps` under `goarch=amd64` and
  `goarch=arm64` produces the same module set for `./cmd/vole` (same hash over the
  module list). Only the compiled files differ, and the SBOM is module-level.

Licences come through as CycloneDX *evidence* rather than asserted conclusions:
10 MIT, 5 BSD-3-Clause, 2 Apache-2.0, 4 BSD-Source-Code across 22 components. That
is one pinned tool doing the detection, which #95 can build its allowlist on
instead of adding a second scanner.
