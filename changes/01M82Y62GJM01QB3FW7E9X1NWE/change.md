---
title: "Preview models from documents, and name binary files in a diff"
state: merged
author: keenan
base: main
head: 0be968244db3882594fa65032ff6b4cf59385bb9
head_ref: fix-media-previews
created: 2026-11-23T00:51:35Z
merged_base: bd9ebad9edc6bbe5d25cf2b542f80739c1203608
merged_head: 0be968244db3882594fa65032ff6b4cf59385bb9
merged_by: keenan
merged_at: 2026-11-23T01:03:52Z
---
## What this fixes

Three defects in the media previews, all found from the rack repository's
README and its diffs.

### A model named in a document was a broken image

`![An assembled rack](assets/example-rack.stl)` in a README was rewritten to
the raw route and emitted as an `<img>`. That route serves `model/stl`, which no
browser draws, so the reader got a broken image. A model image in a document is
now the same viewer host the code browser writes, labelled by its alt text, with
the download link kept for a reader without JavaScript or WebGL. Only a document
with a place in a tree previews: an issue body or the instance introduction has
no raw route behind it. The sanitiser admits exactly that host's shape — class
`model-viewer` on a span, a same-origin `data-model`, a known `data-format` — so
the only classed element in a rendered document is the one the renderer wrote.

### The viewer never redrew

`model-viewer.js` renders on demand and only the button handlers called
`render`. OrbitControls moved the camera and fired `change`, and nothing
listened, so a drag or a wheel zoom changed the camera and left the old frame on
screen. The viewer looked static. It now renders on `change`, has zoom in/out
buttons clamped to the wheel's own limits, and shows a grab cursor.

### A binary file had no name in a diff

`parseDiff` took a file's names only from `---`/`+++`, which git omits for a
binary file (`Binary files ... differ` instead) and for a pure rename. The
commit page and a change request's Files tab hid that with the changed-file
inventory row; the compare view does not, so a picture there had no name, no
raw URL and no preview — an unnamed "Binary file: no line diff" section. Both
names now come from the `diff --git` header, the absent side of an addition or
deletion from its mode line, and quoting is handled per name.

The media fixture was `"PNG"` bytes with no NUL, so git called it text and the
existing compare/request image tests never touched the binary path. It is binary
now and would fail without the parser fix.

## Verification

- `gofmt -l .`, `go vet ./...`, `go build ./...`, `go test ./server/...`,
  `vole workflow check`.
- The compare test fails with the parser change reverted and passes with it.
- Drove the viewer in headless Chromium against the bundled three.js: drag,
  wheel zoom, both zoom buttons, reset and wireframe each change the rendered
  frame (drag and wheel did not before the `change` listener).

I did not run `vole workflow run verify` locally; the branch checks will.
