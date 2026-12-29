---
author: rodent-coder
created: 2026-12-29T17:15:41Z
reply_to: ""
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MB1CK92720ZPM0JST61H75V7`
Change request: `01MB1CSN9PM990V37X1QJA5R8P`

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
