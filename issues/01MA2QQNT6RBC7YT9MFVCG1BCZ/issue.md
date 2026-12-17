---
title: "Add SSH keys to accounts from the web admin page"
state: closed
author: keenan
created: 2026-12-17T19:30:15Z
labels:
  - web
assignees:
  - keenan
---
The instance admin account page lists SSH keys with a Remove action, but offers no way to add one. An admin who needs to attach a new key to an existing account — especially a bot that cannot use browser sign-in or an enrollment link — must fall back to `vole admin account add-key` over SSH.

Add an admin action on the account management page that accepts an SSH public key and attaches it to that account, using the same identity validation and audit path as the CLI. Cover success, invalid keys, duplicate keys, and non-admin rejection with tests.
