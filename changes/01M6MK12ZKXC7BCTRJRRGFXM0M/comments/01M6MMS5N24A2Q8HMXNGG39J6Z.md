---
author: keenan
created: 2026-11-05T01:22:11Z
reply_to: ""
---
Pushed `ea21f92`: account management moved to the users directory.

- The Admin **Accounts** tab no longer renders the whole roster. It keeps the
  invite form and the bot form, and links to `/u` for anything that changes an
  existing account.
- `/u` already pages at 50, searches, filters by status, and sorts, so it scales.
  An instance admin now gets a **Manage** action on each row (header and cell are
  only rendered for an admin) that opens `/users/<name>`.
- The account page keeps its own instance-admin gate, so the column is
  presentation only; a non-admin who types the URL still gets a 404.
- Removed the roster query (one session listing per account) that the tab used to
  do on every load.

`./vole workflow run verify` passes, including a test that a non-admin sees no
Manage column and that an admin does.
