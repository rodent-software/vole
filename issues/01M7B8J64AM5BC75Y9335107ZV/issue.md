---
title: "vole change merge rejects the shared #number alias"
state: closed
author: keenan
created: 2026-11-13T20:11:11Z
labels:
  - bug
assignees:
  - keenan
---
The change request commands document a shared issue/change number alias, and show, comment, update, and approve resolve it locally. The server-side merge path passes the literal argument to landing.Prepare instead.

In a throwaway instance, change #2 could be shown and approved as 2, but vole change merge 2 failed with 'requests: no request 2'. Passing the full ULID is the workaround.

Resolve the number to its ULID before calling client.MergeChange, or resolve it on the server, and add an integration test for merging by number and #number.
