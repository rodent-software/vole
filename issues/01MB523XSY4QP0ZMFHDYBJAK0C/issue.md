---
title: "Batch review comment writes into one metadata commit and push"
state: closed
author: keenan
created: 2026-12-31T03:25:53Z
assignees:
  - rodent-coder
---
The lemming review agent posts a review as one `vole change comment` invocation per inline finding plus one more for the summary. Each invocation repeats the full metadata write path: fetch the metadata branch over SSH, `ResolveActor` (`vole-whoami`), `LoadRoster` (`vole-roster`), local commit, and one `git push` with pre/post-receive hooks. Each SSH round trip is ~1.2–1.3s here, so a comment write takes ~7s; a review with six findings spends ~40–50s just posting them sequentially.

Please add a batch write path for review comments, for example a `vole change review` / batch `vole change comment` command (or library API) that accepts:

- multiple top-level review comments/findings with anchors and kinds,
- the review summary comment,
- optionally thread replies and resolve flags for existing finding threads,

and applies them in **one metadata commit and one push**.

Requirements:

- One fetch, one identity resolution, one commit, one push for the whole batch.
- Preserve existing validation, ownership, timestamp/id generation, and attachment rules for every comment before the push lands; a rejected batch should not land a partial update.
- Preserve comment IDs and anchors the same way individual commands do, and emit the same metadata content/semantics as separate writes.
- Report the created comment IDs so callers (lemming) can use them.
- Consider batching server-side event handling for the single push so review findings can still be observed without paying for N separate CLI/SSH cycles.

This is the main latency win for lemming review runs; enabling Pi's grep/find/ls tools and prompt guidance address model time separately.
