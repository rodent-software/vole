---
title: "Serve LFS objects in raw and blob views"
state: merged
author: keenan
base: main
head: 54bbbe45eadc398d4c1039a3b4b41d257e97083e
head_ref: lfs-web-views
closes:
  - 01M7XRX2XFW13B3Q2XVRXHQX32
created: 2026-11-21T01:09:22Z
merged_base: fc5481e3e41a57dfeae310da37b15bcf21440a46
merged_head: f4c2aa8375f20364cf5e8f8d1e2449c3f02fb372
merged_by: keenan
merged_at: 2026-11-21T03:29:25Z
---
Closes the last gap from the game-engine spike: an LFS-tracked asset was a pointer everywhere in the browser.

`Web.openBlobSource` reads at most one pointer's worth of the committed blob. When it parses as a pointer, the object is opened through `Web.LFS.Open(repo, oid)` — the repository namespace, not the shared pool — so a private repository and another repository's object keep the 404 they had.

- **raw** serves the object with `http.ServeContent`, so Range, HEAD, ETag and conditional requests work on the asset. The object id is the validator. An image gets its real type; SVG keeps the inert CSP.
- **blob** feeds the object into the existing media/model preview logic. Preview caps and the displayed size use the object size, not the pointer's 130 bytes.
- A pointer whose object is missing says so: raw answers 404 with a message, and the blob page shows the pointer plus a note.
- Ordinary files put the sniffed head back in front of the git stream, so their download and range behaviour is unchanged.

## Stacked

This builds on `render-media-previews`, which supplies the raw type mapping and the preview UI; that branch has not landed yet. Retarget this request to `main` after it does.

## Tests

`server/lfs_web_test.go` covers raw bytes, type and ETag, a byte range on the object, the image preview, source of a textual Unity scene tracked in LFS, and both halves of the missing-object path. The existing raw/media tests still pass, so the non-LFS path is unchanged.

The archive fix is #342; this change does not depend on it.
