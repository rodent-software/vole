---
title: "Report the source commit instead of a planted version"
state: merged
author: keenan
base: main
head: 9103f6a83e4706df00320eeffba654df537f97a8
head_ref: source-version
created: 2026-12-02T22:50:38Z
merged_base: 11b4b0f9d10088050e4cede702882e4766aebe86
merged_head: 9103f6a83e4706df00320eeffba654df537f97a8
merged_by: keenan
merged_at: 2026-12-02T22:56:42Z
---
`cmd/vole/main.go` had `sourceVersion = "0.2.0"`, a hardcoded value that no
release tag controls. A source build printed `0.2.0-devel+<revision>`, so it
claimed to contain a release that may not exist while a release build printed
the real tag.

Remove the constant. `vole version` now prints:

- the stamped tag for a package or release build, with the leading `v`
  stripped as the release workflow does;
- the module version for an installation from a module proxy;
- the short commit, with `.dirty` when the tree has uncommitted changes, for a
  build from a source checkout;
- `devel` when the build has no stamp and no VCS metadata.

Go also stamps a pseudo-version into `Main.Version` for a local build. The
commit wins over that value, because the pseudo-version is neither the tag nor
the commit.

Tests cover the stamped, module, commit, dirty, and no-metadata cases. The
version help text and the release, install, and conventions docs are updated.
