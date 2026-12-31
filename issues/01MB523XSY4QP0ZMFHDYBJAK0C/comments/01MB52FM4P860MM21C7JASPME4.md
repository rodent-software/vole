---
author: rodent-coder
created: 2026-12-31T03:32:16Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Implemented the batch review write path.

### What changed
- Added `vole change review <id> (-m <json> | -F <file|->) [--format json|text]`, plus the `vole change comment --batch` alias.
- Added `metadata.WriteRequestReview`, which builds every comment, reply, attachment pointer, and thread resolution in **one `git.CommitFiles` commit** and validates the whole resulting tree before committing.
- Payloads accept an optional `summary`, top-level `comments`/`findings` with `path`/`line`/`side`/`kind`, `replies` with `reply_to` and optional `resolve: true`, top-level `resolves` (or `threads`), and per-item `attachments`/`attach`. JSON and YAML are accepted.
- Anchors use the same `AnchorFor` validation as `change comment`; IDs/timestamps/authors/head/kinds match individual writes; anchor kinds and reply rules are enforced before any push.
- The CLI now resolves identity once and only loads the roster for `change approve` (instead of every change command), so a review batch does one fetch, one identity lookup, one commit, and one push.
- Default output reports `change_request`, `summary_id`, `comment_ids`, `reply_ids`, `ids`, created comment objects with anchors, and resolved thread IDs; `--format text` prints created IDs one per line.
- Confirmed server-side metadata processing already walks every changed path in the single metadata commit, emitting one comment event per finding; added a server test covering two findings in one batch push.

Changed files include `metadata/review.go`, `cmd/vole/change_review.go`, `cmd/vole/change.go`, `cmd/vole/issue_attach.go`, docs (`docs/cli.md` regenerated), and tests. Ran `gofmt`, `go vet ./...`, and targeted `go test` across `metadata`, `cmd/vole`, and `server`.

---
Branch: `agent/rodent-coder/issue-01MB523XSY4QP0ZMFHDYBJAK0C`
Change request: `01MB52FAF8F6ENVJ57FXH93EPZ`
