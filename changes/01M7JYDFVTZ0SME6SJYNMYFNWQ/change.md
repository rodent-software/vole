---
title: "Let releases change until a channel names them, and attach files from the browser"
state: merged
author: keenan
base: main
head: 214e7ea67ccb37d356a52097f8ce838bdf4c1731
head_ref: release-mutability-and-web-attach
closes:
  - 01M7JYCZJVT7BG23J10HQV98QG
created: 2026-11-16T19:47:47Z
merged_base: 502119f46893fb21e5c6c5b1d8dc563c31862057
merged_head: 214e7ea67ccb37d356a52097f8ce838bdf4c1731
merged_by: keenan
merged_at: 2026-11-16T19:53:47Z
---
Closes #293.

## What changes

**Releases are mutable.** `releaseFindings` no longer refuses a tag move or a
pointer change on its own. Notes are the tag message, so editing them re-tags
the same commit; files can be added, replaced, or removed. The old rule refused
all of that from the first attached file, which is also why the browser drew an
"edit notes" link that led to a dead-end form.

**A channel freezes its target.** The hook opens the channel table from the
instance database (it already opens that database for the ACL, roster, and
locks) and refuses any change to a tag a channel names: a tag move or delete,
and an added, replaced, or removed pointer alike, because a channel serves the
whole tree. The refusal names the channels and the command that moves them.

The web uses one helper, `Web.releaseRefusal`, for the edit form, the attach
form, the release page button, and the list's "edit notes" link, so the drawn
control and the accepted post cannot disagree. A dangling channel still counts
as naming the release, matching the gate. The admin override stays and is
audited as `release.rewrite`, which keeps a release a forgotten channel froze
repairable.

**Browser attach.** `POST /<repo>/releases/<tag>/attach` on the Artifacts card,
taking files, a directory (`webkitdirectory`), and an optional publish-under
prefix. The body is read as a multipart stream rather than through
`ParseForm`/`ParseMultipartForm` because `Part.FileName()` applies
`filepath.Base` and would drop the paths a folder upload carries. Each part is
spooled to a temp file in the store's own tmp directory while being hashed, so
the object id is known before the first store write; bytes are stored first and
pointers written second, with the same `metadata.WriteReleasePointers` the CLI
calls. Cross-origin posts are refused before the body is read, the CSRF field is
checked before anything is stored, and the per-repository object quota is
checked against the spooled sizes (counting only objects not already linked) so
a refusal leaves the store untouched.

`beginWrite` grows a `repoWriteContext` sibling so the multipart path shares the
ACL check and the contributor budget instead of copying them.

## Notes for review

- The channel rule is deliberately strict: adding a *new* path to a channeled
  release is refused, not only replacing one. A tag workflow attaches before a
  channel is set, so CI is unaffected, and a rule with per-operation exceptions
  would be harder to state than "move the channel first".
- Mutating a release is visible outside Vole: an edited tag needs
  `git fetch --tags --force` in an existing clone, and the source-archive `ETag`
  (the tag object id) changes without the tree changing. `docs/releases.md` says
  so.
- `metadata.TagWithArtifacts` had one caller — the old edit lock — so it and its
  assertions are removed rather than left as a second way to ask the question.
- `format.Names` moves the "a, b and c" join into `internal/format` because the
  hook and the web explain the same rule.

## Verification

- `go build ./...`, `go vet ./...`, `gofmt -l`
- `./vole workflow check`
- `./vole workflow run verify` (all jobs: format, vet, build, licenses,
  govulncheck, packages, deployment files, markdown links, generated CLI
  reference, MkDocs strict build, `go test -race`)
- New tests: `TestReleaseCanBeEditedAfterPublication`,
  `TestChanneledReleaseIsFrozen`, `TestAdminCanRepairAChanneledRelease`,
  `TestAttachFromTheBrowser`, `TestAttachRefusalsFromTheBrowser`,
  `TestEditNotesAfterAttachingFiles`, `TestChanneledReleaseIsLockedInTheBrowser`,
  `TestNamesJoinsLikeASentence`.
