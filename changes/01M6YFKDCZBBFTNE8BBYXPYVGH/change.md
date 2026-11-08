---
title: "Drop the header from the default instance profile README"
state: merged
author: keenan
base: main
head: a407c4affead34b9b2cee929daefca74615b4fe6
head_ref: 01M6YFHACAW6KGBTA2KZ3GC36Q-default-profile-readme
closes:
  - 01M6YFHACAW6KGBTA2KZ3GC36Q
created: 2026-11-08T21:04:03Z
merged_base: 8f0f3e8d3ad9b7d83281bb16b661140e420c112b
merged_head: 918b2f46356a36c91cd0f6e3cbd54bdae268e04a
merged_by: keenan
merged_at: 2026-11-08T21:08:17Z
---
The starter `profile/README.md` from `vole admin init` repeated the landing page
heading (`# <instance_name>`), so the home page showed the forge name twice,
and the file said nothing about how to replace the text or where the other
instance files live.

This drops the header — the page already renders `instance_name` — and replaces
it with one line naming `profile/README.md` as the file to edit plus a link to
the instance repository's own overview at `/r/<instance_repo>`. The name comes
from the configured `instance_repo`, not a hard-coded `vole-instance`.

`Template` and `Ensure` now take the repository name instead of the instance
name, which the template no longer uses; both callers are updated. Existing
repositories with history are untouched.

## Testing

- `go build ./...`
- `go test -tags sqlite_fts5 ./forge/...`
- `./vole workflow run verify` — ok: 1 job

New `forge/instancerepo/seed_test.go` asserts the starter has no heading, links
to `/r/<repo>`, and degrades to plain text when no repository name is available.
