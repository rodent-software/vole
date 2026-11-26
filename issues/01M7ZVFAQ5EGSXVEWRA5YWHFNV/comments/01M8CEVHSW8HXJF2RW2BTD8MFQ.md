---
author: keenan
created: 2026-11-26T17:36:05Z
reply_to: ""
---
Two corrections from testing the real tap flow:

1. **Tap name**: it is `rodent-software/homebrew-tap`, not `rodent-software/vole`.
   The latter read as a per-project tap, which is wrong for a shared tap. The
   `<org>/homebrew-tap` label is the convention every multi-project org tap uses
   (goreleaser, aws, mongodb), and `brew install <project>` picks the formula.
   Homebrew's own output displays it as `rodent-software/tap` (it strips the
   `homebrew-` prefix), but the tap command and clone URL stay
   `rodent-software/homebrew-tap https://rodent.software/homebrew-tap.git`.

2. **Linux binaries**: `brew tap` validates every formula on every platform, so a
   formula with only `on_macos` blocks fails the tap outright with "requires at
   least a URL", even on a Mac. Vole ships `vole-linux-*`, so the formula now has
   matching `on_linux` blocks; the tap succeeds and `brew audit vole` is clean.
   The autobump changed to read the asset set from the formula's own `url` lines,
   so a future macOS-only project does not need a split code path.
