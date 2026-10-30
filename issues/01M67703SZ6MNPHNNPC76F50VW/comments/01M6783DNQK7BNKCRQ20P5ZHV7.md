---
author: keenan
created: 2026-10-30T20:30:28Z
reply_to: ""
---
Stage 2 is #115 ("Search issues, changes and comments from one page"), based on
`perf/fewer-git-processes` now that #112 and #114 have landed there.

It adds the FTS5 `search` table (fed by the same refresh as the list rows,
including comment bodies and deletions), `GET /search` linked from the header,
exact `#42`/id-prefix results ahead of ranked text matches, and ACL filtering by
passing the query only the repository ids the viewer may read. Search refreshes
the repositories it may see before querying, so freshness does not depend on a
page having been visited.

The build now asks for FTS5: the verify/release images and workflows, README,
getting-started and CONTRIBUTING pass `sqlite_fts5` beside `libsqlite3`, and
packaging notes that the system SQLite must include it. A build without the tag
fails at `index.Open` with that reason rather than a bare "no such module".

Not in stage 2: a per-repository unified search page (the existing issue/change
filters and code search are unchanged), and a push-time index refresh from the
pre-receive hook — a search currently resolves each visible repository once.
Stage 3 (detail pages and the activity feed off git) is next, after #99's harness
gives us numbers.
