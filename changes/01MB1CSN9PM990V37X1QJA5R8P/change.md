---
title: "Address #659: Comment workflow triggers not working"
state: merged
author: rodent-coder
base: main
head: 6315a8136638cdcc66e94d6b67d1f47ef0d03dda
head_ref: contrib/rodent-coder/issue-01MB1CK92720ZPM0JST61H75V7
closes:
  - 01MB1CK92720ZPM0JST61H75V7
created: 2026-12-29T17:15:33Z
merged_base: 2d360a89246d51a1b8a3785fa5fc80958a44798e
merged_head: a4f95421a3e94e170973feb239d724ab87ca24c4
merged_by: keenan
merged_at: 2026-12-29T20:12:18Z
---
Automated implementation by `rodent-coder` for issue `01MB1CK92720ZPM0JST61H75V7`.

Run: `01MB1CK9DDJN7VH2XQM0RH1NFK`

### Summary

Implemented the comment-trigger fix.

Changes:
- `.vole/workflows/reviewer.yaml`: added an `on.comment` trigger for `created` comments that mention or reply to `rodent-reviewer`, gated to `author.role: maintainer`.
- `server/events.go`: comment events on change requests now include top-level `base_sha`, `head_sha`, and `changed_files`, matching change-request events so review triggers can fetch and diff the proposed head.
- `server/events_test.go`: added a regression test covering a change-request comment mentioning `rodent-reviewer` and verifying the review context payload.
- `docs/workflows.md`: documented the change-request comment review fields.

Checks run:
- `gofmt -w` on changed Go files
- `git diff --check`
- `go vet ./server ./ci ./metadata ./cmd/vole`
- Targeted server event tests including the new regression test
- Targeted `ci` and `metadata` tests
- Temporary parser check validating all `.vole/workflows/*.yaml`, including reviewer mention/reply matching (removed afterward)
