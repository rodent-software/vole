---
title: "Named release channels with a generic file route"
state: closed
author: keenan
created: 2026-11-14T00:15:23Z
assignees:
  - keenan
---
A release has no stable alias. `/<repo>/releases/<tag>` names one exact tag, and
there is no way to say "the current stable release" or "the beta channel" without
changing every download URL. That blocks a stable apt/yum source and any other
static client that needs a URL that follows the current release.

## Scope

A channel is a mutable metadata pointer to one immutable release:

- Store `channels/<name>.md` on the `vole` branch with the target tag name, the
  target tag object SHA, who moved it, when, and a short description.
- One target per channel. A release may be in several channels (`stable` and
  `latest`). Moving a channel is a metadata commit, not a tag move, so it is
  history-visible and needs no re-signing.
- `vole release channel set|list|clear`; only maintain or admin may move a
  channel; record it in the audit log.
- A channel validates that its target is an annotated tag and that the tag object
  still matches. A dangling channel renders a clear 404, not a server error.
- `GET /<repo>/channels/<name>` renders the target release (or redirects to the
  canonical release page) with a channel banner.
- `GET /<repo>/channels/<name>/<path...>` serves the target release's artifact
  tree under the stable alias. It is a generic file tree: no package manager is
  named anywhere in the route, handler, metadata, or tests.
- Serving rules match release artifacts: private repository 404, OID ETag,
  Range/HEAD, `Cache-Control: public, max-age=0, must-revalidate`, no directory
  index, and `application/octet-stream` plus `Content-Disposition: attachment`
  for every file so a release cannot inject HTML/SVG into the forge origin.
- Add channels to the read index so release pages can show badges and channel
  resolution does not read Git per request.
- Document the model and the client examples (apt, yum, and one non-package use
  such as a static Go module proxy or a plain file tree).

## Depends on

Release artifacts as validated file trees (the channel route has nothing to
serve until paths exist).

## Non-goals

- No `/apt` or `/yum` routes. Package layouts are directories in the release
  tree, chosen by the release workflow.
- No server-side package metadata parsing, signing, or key management. Signatures
  and indexes are release artifacts produced by CI.
- No OCI registry or API-based package protocol.
- No automatic promotion from the tag workflow: the runner attaches artifacts
  after the steps, so a step cannot verify them. Promotion is a maintainer action
  after the run finishes.

## Acceptance criteria

- [ ] `vole release channel set stable v0.2.0`, `list`, `clear` work over SSH.
- [ ] A contributor cannot move a channel; a maintainer can; the move is audited.
- [ ] A channel pointing at a deleted or rewritten target 404s with an
      explanation and lists as dangling in `channel list`.
- [ ] `/<repo>/channels/stable` shows the target (or redirects to it).
- [ ] `/<repo>/channels/stable/apt/Packages` and any nested path serve the exact
      bytes of the target release, with ETag/Range and revalidation.
- [ ] The server code contains no apt/yum/deb/rpm/repomd identifiers.
- [ ] A neutral fixture (`foo/index.txt`, `foo/deep/blob.bin`) proves the generic
      route; apt- and yum-shaped fixtures are consumers, not branches in the code.
- [ ] Existing release and repository pages are unchanged when no channel exists.
- [ ] `vole workflow check` and `vole workflow run verify` pass.
