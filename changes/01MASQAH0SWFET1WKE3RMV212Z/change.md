---
title: "test: cover web pages and raise the coverage floor"
state: open
author: keenan
base: main
head: b8294b8f96434e5e26f406b58d7ad32a4212e105
head_ref: quality/coverage-round2
created: 2026-12-26T17:45:36Z
---
Raise statement coverage from 51.9% to 60.1% (server/web from 25.0% to 57.0%) by exercising the existing web fixture:

- Issue and change request pages, in-place and standalone detail edits, comments, approvals, activity feeds, overview, code browsing, commits, compare, history/blame, markdown previews, releases, channels, account credential/session writes, and instance-admin pages and access rules.
- Focused unit tests for account, activity, admin, audit, URL, tree/diff, comment-thread, overview, and language helpers.
- Raise the verify coverage floor from 51.5% to 59.5% and update DEVELOPMENT.md.
