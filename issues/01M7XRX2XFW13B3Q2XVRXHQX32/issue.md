---
title: "P2: Web raw and blob views serve LFS pointers, not assets"
state: closed
author: keenan
created: 2026-11-21T00:43:05Z
labels:
  - bug
  - p2
  - web
assignees:
  - keenan
---
The code browser reads blobs straight from Git. It never consults the LFS store, so an LFS-tracked asset is served and rendered as its pointer file:

- `GET /<repo>/raw/<ref>/Assets/Art/Hero.png` returns the 130-byte pointer with `Content-Type: image/png` and `Content-Length: 130`. An `<img>` in a README, or a browser opening the URL, sees a broken image.
- `/<repo>/blob/<ref>/Assets/Art/Hero.png` shows pointer source instead of the texture preview.

Game teams expect to browse assets in the forge. The store is already on `Web.LFS`, and `Web.open` has applied the repository's read rule, so the raw path can open the object through the repository namespace without widening access.

## Fix

When a blob parses as an LFS pointer, resolve it through `Web.LFS.Open(repo, oid)`:

- `raw`: stream the object with the path-derived content type, support Range/HEAD, and use the object id as the validator.
- `blob`: use the object bytes for the existing media/model preview logic, with the same size caps. A missing object should say so rather than render a pointer as the file.

Acceptance: a raw LFS image returns the asset bytes and type; the blob page previews it; private repositories and another repository's objects still answer 404; tests cover raw and blob views.
