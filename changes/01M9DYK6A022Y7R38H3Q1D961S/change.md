---
title: "Show the runner's setup as the first step of a run"
state: merged
author: keenan
base: main
head: aa0670dc9aa5eb253c5d5cccb8e71293efc13b86
head_ref: setup-step-in-run-steps
closes:
  - 01M9DY7SPRJ644F9QR6V4609F9
created: 2026-12-09T17:46:05Z
merged_base: 6018339a4e21fe09a057b49bf1114dbfaef79242
merged_head: aa0670dc9aa5eb253c5d5cccb8e71293efc13b86
merged_by: keenan
merged_at: 2026-12-09T17:53:17Z
---
The runs page put a setup failure in the Duration card: "never started", the
runner's reason, and a re-run note under a clock. That is not where a reader
looks for why an image would not build, and the step list below said nothing
about the work the machine had already done.

This records the runner's own setup — the clone, the image build or pull, the
environment, and the services — as a step. It is stored as step 0 so workflow
steps keep their numbers, sent live while it runs so the image build's output
can be tailed, and kept in the finish record with its own timing and log range.
A failure before the first workflow step closes the step as failed; the run is
still **could not run**, and the runner's reason now appears in the step that
stopped. Older records have no setup step and read as before; an older server
ignores the field, so a new runner can finish against one.

The Duration card keeps only its status note. The setup row comes first, opens
on load when it failed, and a successful run still opens on its first workflow
step rather than on the image build. `vole run show` names the row too.

Verification: `gofmt -l ci server cmd`, `go vet ./...`, `go test ./...`, and
`vole workflow check` pass. `vole workflow run verify` could not complete in
this environment: the local guest ran out of disk while copying the checkout
(`/dist` is 980M of ignored build output), before any step ran.
