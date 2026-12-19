---
title: "Add a shared markdown editor with integrated attachments"
state: merged
author: keenan
base: main
head: bd669b96cbb621f46e13ed82eb48f6c7aacfc3a5
head_ref: markdown-editor
closes:
  - 01MA87RJN2CT4NPT4FX3ZJD9Q8
created: 2026-12-19T22:53:21Z
merged_base: 13268a03258419dd35e76312ddae1d61933e4f80
merged_head: bd669b96cbb621f46e13ed82eb48f6c7aacfc3a5
merged_by: keenan
merged_at: 2026-12-19T23:12:35Z
---
Every markdown field now uses one shared editor instead of a bare textarea, and records that support attachments keep their picker inside the editor frame rather than a separate raw file input.

- Write/Preview switch: Preview posts to a new CSRF-checked `/<repo>/markdown/preview` route that renders through the same goldmark sanitizer and attachment-base resolution as the published page; pending selected files resolve to local blob URLs in the preview.
- Formatting toolbar: bold, italic, heading, link, quote, code, bulleted and numbered lists, with Ctrl/Cmd+B, I, K shortcuts, operating on the selection and preserving focus.
- Attachments: Attach button, drag-and-drop, pasted files/images, and removable file chips with sizes. The original multipart `attachments` input still submits; with scripts off the native input stays visible in the same frame.
- Applied to new/edit issue and change descriptions, comments and comment edits, inline review comments (now multipart with attachments shown in the inline note), release notes, and channel descriptions. Field names and backend routes are unchanged.
- No new dependencies or inline styles/scripts; preview is a logged-in, same-origin, CSRF-checked endpoint.

Verified with `CGO_ENABLED=0 go test ./...`, `go vet ./...`, `gofmt`, `scripts/check-links.py`, `node --check server/web/static/app.js`, and build-binary `vole workflow check`. Browser-checked locally through dev login: formatting, preview (including attachment resolution and pending-file blobs), drag-and-drop attachment submission via HTMX multipart, inline review comment attachment, no-script fallback, desktop and mobile layouts.
