---
title: "Re-render account forms with their error and input"
state: merged
author: keenan
base: main
head: b61d5f33e5e4ae3817d8f5ad34a018e3186783c2
head_ref: 546-account-form-errors
closes:
  - 01MABJHKXMZX94RCGDG5JV53S9
created: 2026-12-21T05:55:14Z
merged_base: dbc53975af534a80959e400076690ec85cd35e44
merged_head: b61d5f33e5e4ae3817d8f5ad34a018e3186783c2
merged_by: keenan
merged_at: 2026-12-21T06:46:53Z
---
Account writes now render the Account page with a styled error instead of replacing it with plain text. Invalid SSH keys keep the pasted key in the textarea, and invalid passkey labels keep the submitted label in the row being edited.

Verification: go test ./... -count=1; go vet ./...
