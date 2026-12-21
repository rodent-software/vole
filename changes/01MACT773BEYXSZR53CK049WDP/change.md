---
title: "Put Markdown editors last in forms"
state: merged
author: keenan
base: main
head: a5fb5dc9a8c2fda280b60d77e6c846e345447a50
head_ref: markdown-editor-last
closes:
  - 01MACT4DADRE1QZ924EP04X7ST
created: 2026-12-21T17:26:06Z
merged_base: 8c4090f00bb314bb40d4b281353a784ea2842fe9
merged_head: 453f4ebad7dfc754d0c1a9ce800766ebc00035db
merged_by: keenan
merged_at: 2026-12-21T17:29:25Z
---
Keeps the shared Markdown editor as the last field on forms that also collect short metadata, immediately before the form actions.

- On the new issue form, Title, Labels, and Assignees now sit above Description, so the editor is the last field before Cancel/Open issue.
- On the new change form, the helper notes (required linked issue, and the no-branch hint) now sit above Description so the notes do not appear beneath the editor.
- Checked the remaining forms that use the shared editor: edit issue, edit change, new release, new channel, comments, and profile bio already end with the editor.
- Extended the browser tests to assert the field order on the new issue and new change pages, including the linked-issue helper note remaining above the editor.

Verification: `go test ./... -count=1`, `go vet ./...`, `go run ./cmd/vole workflow check`, `node --check server/web/static/app.js server/web/static/auth.js`, and `git diff --check`. Captured desktop and mobile screenshots in Chromium and verified the editor is the final field before the action row on both forms.

## Screenshots

### New issue (desktop)

![New issue form with Description below Labels and Assignees](attachments/new-issue-desktop.png)

### New issue (mobile)

![New issue form on mobile with Description last](attachments/new-issue-mobile.png)

### New change (desktop)

![New change form with Description below Closes and the branch hint](attachments/new-change-desktop.png)
