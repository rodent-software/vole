---
author: keenan
created: 2026-10-30T21:44:38Z
reply_to: ""
---
Pushed a second commit that turns the harness into #100's route set: clone,
clone-large, blob-small, blob-limit, raw-small, raw-limit, raw-range, overview,
tree, commits, compare, change, issue, search-code, search-find, artifact,
artifact-range and site, plus a small and a large repository to make the two
clone numbers different, a change with a 4000-line diff, and a hosted site.

`VOLE_LOAD_SCENARIO=all` runs them in order. The numbers per route at
concurrency 4 (5 s each), the clone runs at 16 and 24 concurrent, and the
observations are recorded on #100. This request now closes #100 as well, since
the scenario set is what that issue asked for.

One finding became its own issue: `/raw` ignores `Range` and sends the whole
8 MiB blob for a 64 KiB range (#119, with the measurement and the comparison
against the artifact route, which answers 206).
