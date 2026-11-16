---
title: "Let releases change until a channel names them, and attach files from the browser"
state: closed
author: keenan
created: 2026-11-16T19:47:30Z
labels:
  - web
assignees:
  - keenan
---
## Problem

A release stops being editable the moment the first file is attached. That
conflates two different promises:

- a **release** is a named, annotated tag with notes and files, and a mistyped
  note or a rebuilt binary is a normal thing to correct without cutting a new
  version;
- a **channel** is the stable URL that a package manager or a download script
  points at, and it must not change while something is following it.

Today the tag, its notes, and its file pointers are all frozen together, and the
browser offers an "edit notes" link that leads to a form it will refuse. The CLI
also has no way to attach from the browser, so publishing a release needs two
interfaces.

## Scope

1. A release is mutable: notes can be edited, and files can be added, replaced,
   or removed after publication.
2. A release that a channel names is frozen until the channel names another
   release. Pre-receive, the edit form, the attach form, and the list link all
   apply that one rule.
3. The release page can attach files — including a directory tree and an
   optional publish-under prefix — writing the same metadata pointers as
   `vole release attach`.

## Acceptance criteria

- Editing notes after a file is attached succeeds and leaves the attached
  pointers untouched; `git push --force` of a re-tagged release is accepted when
  no channel names it.
- Pushing a tag move, a tag delete, an added pointer, a replaced pointer, or a
  removed pointer for a channeled release is refused with a message that names
  the channel and how to move it; an admin override is audited as
  `release.rewrite`.
- The browser hides the edit link and the attach form for a channeled release
  and refuses the posts with the same explanation.
- A browser attach stores bytes first and pointers second, refuses before storing
  anything when the path is invalid, the file/directory shape conflicts, or the
  object-store quota would be exceeded, and produces an artifact that downloads
  byte-for-byte and is visible in a clone of the `vole` branch.
- A browser upload keeps a directory's relative paths.
- Docs (`docs/releases.md`, generated `docs/cli.md`) describe the new rule.
