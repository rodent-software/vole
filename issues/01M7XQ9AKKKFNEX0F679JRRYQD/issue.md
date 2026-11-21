---
title: "Render images and 3D models in the source, diff, and Markdown views"
state: closed
author: keenan
created: 2026-11-21T00:14:49Z
labels:
  - web
assignees:
  - keenan
---
Vole shows a file's bytes but never what the bytes are. A PNG referenced from a
README is served as `text/plain`, so a browser only draws it by sniffing; an SVG
does not draw at all. The source view calls every binary a download, a commit
that changes an image says "binary file: no line diff to show", and the instance
introduction cannot reach `assets/logo.png`.

Game and 3D-printing repositories are full of pictures and meshes, and reviewing
them on a forge means seeing them.

## Scope

- Serve an allowlisted set of image extensions with their real type from
  `/raw`, keeping `nosniff`; serve SVG with an inert CSP, and keep every other
  extension `text/plain`.
- Show an image in the blob view instead of the binary card, and show both sides
  of a changed image in the commit, compare, and change-request diffs.
- Resolve `assets/...` in the instance introduction to
  `/-/static/custom/assets/...`.
- Add a lazy 3D viewer for `.stl`, `.obj`, `.gltf`, `.glb`, and `.3mf` in the
  blob view and diffs, with a vendored three.js bundle, orbit/zoom, reset, and
  wireframe. Keep the download link for readers without JavaScript or WebGL.
- Document the supported formats and limits.

## Acceptance criteria

- `Content-Type` and `nosniff` on `/raw` match the allowlist, and an HTML blob is
  still plain text.
- An SVG blob can be read as source and previewed as an image.
- A changed image or model shows before/after panes in all three diff surfaces.
- The instance introduction renders `assets/...`, including `../assets/...`.
- The viewer and its bundle are embedded static assets, load only when a model
  is present, and are released when an HTMX swap replaces them.
- `vole workflow run verify` passes.

Out of scope: compressed glTF (Draco/KTX2/meshopt), OBJ material libraries, and
inline 3D embeds inside Markdown; a Markdown link to a model already opens the
blob viewer.
