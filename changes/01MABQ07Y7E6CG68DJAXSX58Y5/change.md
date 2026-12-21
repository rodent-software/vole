---
title: "Add profile and account tabs, editable bios, and session controls"
state: merged
author: keenan
base: main
head: 5ab8ceb9c93378d5dbad8e35e389529b4b31b05b
head_ref: account-profile-tabs
closes:
  - 01MABPZNPE103RQZ8G7YWKNS3J
created: 2026-12-21T07:10:37Z
merged_base: 3f47ed86aa74c9c06d12118f5567adebf800b63f
merged_head: 5ab8ceb9c93378d5dbad8e35e389529b4b31b05b
merged_by: keenan
merged_at: 2026-12-21T07:10:56Z
---
Profiles now organize their introduction, repositories, and activity into Overview, Repositories, and Activity tabs, with an editable public Markdown bio rendered through the shared sanitizer and mention linker. Account management moves into Profile, Security, and Appearance tabs, adding self-service session sign-out, credential action notices, inline passkey rename, compact row actions, shortened identifiers with copy controls, collapsible add forms, accessible flash/error roles, and passkey ceremony progress labels. Existing device enrollment links, account form error recovery, and mobile table layouts are preserved.

Verification: go test ./... -count=1; go vet ./...; go run ./cmd/vole workflow check; node --check server/web/static/app.js server/web/static/auth.js
