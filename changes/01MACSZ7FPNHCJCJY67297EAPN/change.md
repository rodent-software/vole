---
title: "Polish the shared Markdown editor controls"
state: merged
author: keenan
base: main
head: 8c4090f00bb314bb40d4b281353a784ea2842fe9
head_ref: markdown-editor-help
closes:
  - 01MACSST37Y5TC6CP88653NWCZ
created: 2026-12-21T17:21:44Z
merged_base: 2c2c3eccc6f8dd4e54bf2eca771e70b6134206f6
merged_head: 8c4090f00bb314bb40d4b281353a784ea2842fe9
merged_by: keenan
merged_at: 2026-12-21T17:27:11Z
---
Improves the shared Markdown editor used by issues, changes, comments, releases, channels, and profile bios.

- Replaces the inline "Markdown help" disclosure with a `?` toolbar button that opens an accessible help dialog. The dialog keeps the formatting reference out of the writing area, includes heading, emphasis, list, quote, code, link, and mention examples, and lists the attachment reference only in editors that support attachments.
- Replaces the single Heading 2 control with separate Heading 1, Heading 2, and Heading 3 buttons. Applying the active level removes it, and applying another level switches the line to that level.
- Changes the active Write/Preview mode from a filled accent button to a subtle bottom inset highlight with neutral text, keeping the selected mode clear without competing with the primary page action.
- Updates the editor markup test and the customization documentation.

Verification: `go test ./... -count=1`, `go vet ./...`, `go run ./cmd/vole workflow check`, `node --check server/web/static/app.js server/web/static/auth.js`, and `git diff --check`. Exercised heading insertion/toggling/switching, Write/Preview switching, the help dialog open/close controls (button, Escape, Close, backdrop), and captured desktop and mobile screenshots in Chromium.

## Screenshots

### Write mode (desktop)

![Markdown editor in Write mode](attachments/markdown-editor-write-desktop.png)

### Preview mode (desktop)

![Markdown editor in Preview mode](attachments/markdown-editor-preview-desktop.png)

### Markdown help dialog (desktop)

![Markdown help dialog](attachments/markdown-help-desktop.png)

### Write mode (mobile)

![Markdown editor in Write mode on mobile](attachments/markdown-editor-write-mobile.png)

### Markdown help dialog (mobile)

![Markdown help dialog on mobile](attachments/markdown-help-mobile.png)
