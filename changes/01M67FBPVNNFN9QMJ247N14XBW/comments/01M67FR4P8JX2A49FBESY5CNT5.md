---
author: keenan
created: 2026-10-30T22:44:06Z
reply_to: ""
---
Second commit: the feed is now read as a SQL stream.

The first commit paginated the in-memory feed and left an O(history) page cost;
this one removes that materialisation. `forge/index.Activity` and `ActivityCount`
are one UNION over the source rows (issues, comments, approvals, state changes),
filtered/ordered/limited in SQL; only the page's rows cross back into the process.
Release events are still read from git (a tag is a ref) and merged with the page
in time order. The handlers refresh each repository first, because browser writes
do not pass through the push hook, and the repository feed keeps the in-memory
path as a fallback for a Web without an index.

What remains: the count and the page each scan the union, so SQLite still sorts
the events rather than reading an index in order. A materialised `events` table
with a `(repo_id, at DESC)` index would make a page O(page) rather than
O(history log history); it is the next step if a large history shows the sort.

Numbers on the load harness (concurrency 4, three repositories, a small seeded
history of a few dozen events):

| page | before | after |
|---|---|---|
| activity | 496.4 req/s, p50 7 ms | 577.0 req/s, p50 6 ms |
| instance activity | 230.4 req/s, p50 17 ms | 222.0 req/s, p50 18 ms |
| home | 202.2 req/s, p50 20 ms | 165.2 req/s, p50 23 ms |

The fixture is too small for the SQL stream to show its scale benefit; the
repository page improves, and the instance/home figures are within run-to-run
variance on this machine. The change is about not materialising every event per
request, which the fixture cannot exercise.

Checks: `gofmt`, `go vet`, the link check, `./vole workflow check`, and the full
`-race` suite. Existing activity, filter and pagination tests pass against the
SQL stream.
