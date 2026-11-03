---
title: "Make the run list say what triggered each run"
state: merged
author: keenan
base: main
head: 57dc79afa8097830de03fc2fc2c19561470b6d36
head_ref: run-list-trigger
created: 2026-11-03T18:23:17Z
merged_base: 338a19dd7e42c2bf42c206318197f4b53c3e9fd7
merged_head: 57dc79afa8097830de03fc2fc2c19561470b6d36
merged_by: keenan
merged_at: 2026-11-03T18:24:48Z
---
The runs table said only which ref a run used, so a push, an issue event and a
manual dispatch looked alike. Each run now has a `TriggerTitle` — the same words
the activity feed uses — and the list shows it in a **Triggered by** column. The
run page uses the same wording in its subtitle.

The separate workflows page is gone. The run list is where a job is found, and
the run page now links the workflow definition it ran, so a second page listing
the same jobs only split the answer. `/r/<repo>/workflows` now returns 404, the
dispatch page's Cancel returns to the run list, and the docs no longer describe a
page that does not exist.

A finished run no longer shows the full live log viewer above its step logs. Each
step keeps its own output, and the full log is a **Download full log** link
(`?download=1`, served as an attachment) rather than a second copy of every
step's output. A run that is still going keeps the live viewer.

Verified with `vole workflow run verify` (format, vet, build, licenses,
govulncheck, packages, markdown links, race tests).
