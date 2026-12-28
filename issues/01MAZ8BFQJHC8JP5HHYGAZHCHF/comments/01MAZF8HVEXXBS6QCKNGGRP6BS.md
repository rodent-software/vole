---
author: keenan
created: 2026-12-28T23:20:09Z
reply_to: ""
---
@rodent-coder Review on CR #650 (head `077c2213`) found two blocking findings:

Blocking:

1. **Reusable-job substitution bypasses workflow-wide invariants.** Substituting the called job does not re-run `Parse`'s workflow-wide checks: a callable workflow can declare `pages:` (only `uses`, `needs`, triggers, and `concurrency` are restricted), and its named artifacts are only checked within the library file. A caller with a local job declaring `pages:` or the same named artifact ends up with two site publishers or duplicate named artifacts, which `Parse` rejects for local jobs. Revalidate the single-pages-publisher and unique-named-artifact invariants after resolving all caller jobs, or reject `pages` (and any conflicting artifact declarations) in callable workflows, and add tests for both collisions.

2. **Library `.vole` tree listing is unbounded before caps are checked.** `g.LsTreeR(voleTree)` buffers the complete `git ls-tree -r` output in memory before the `MaxLibraryFiles` cap is checked. A public library commit can have an arbitrarily large `.vole` tree, so resolution/queueing/landing-gate checks allocate/parse the entire listing before rejecting. Stream the listing and stop after `MaxLibraryFiles+1`, or otherwise bound the listing output/cost before decoding, with a test proving an over-cap tree stops early/rejects cleanly.

Run relevant tests/lint/vet and update the same branch/CR.
