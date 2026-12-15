---
title: "Add LFS-backed attachments to issues and change requests"
state: merged
author: keenan
base: main
head: acc592e0ef5b3378d1c7060fa9bcccd4dc9c8c57
head_ref: issue-attachments
closes:
  - 01M9KD1SE0C6SAFVQHFDVAV4XS
created: 2026-12-15T17:16:14Z
merged_base: 1ea7461aa2c7bcbbfabde9714c78eb59fd60d098
merged_head: acc592e0ef5b3378d1c7060fa9bcccd4dc9c8c57
merged_by: keenan
merged_at: 2026-12-15T17:22:16Z
---
Adds user uploaded attachments to issues, change requests, and their comments.

Attachments are standard Git LFS pointer blobs on the `vole` branch beside their owner:

- `issues/<issue>/attachments/<path>`
- `issues/<issue>/comments/<comment>/attachments/<path>`
- `changes/<change>/attachments/<path>`
- `changes/<change>/comments/<comment>/attachments/<path>`

Implementation:
- Metadata parsing, validation, atomic writers, and comment deletion cleanup for attachment pointers.
- CLI `--attach` on relevant `issue`/`change` commands plus `vole issue attach` and `vole change attach`, uploading over the existing SSH `git-lfs-transfer` channel before publishing pointers.
- Browser multipart upload on issue/change create and edit forms and comment composers/edits, reusing the LFS spool/store/quota path from release attachments.
- Markdown relative `attachments/...` link/image rewriting, attachment lists in pages, and access-controlled download routes with safe content types/dispositions.
- Push-boundary ownership checks for contributor attachment writes and updated pointer-hygiene wording.
- Index change detection for attachment paths, metadata tests, and browser upload/download integration tests.

Verification run locally:
- `go vet ./...`
- `CGO_ENABLED=0 go build ./...`
- `go test ./metadata ./server/web ./server/hook ./forge/index ./cmd/vole -count=1`
- Targeted `go test ./server -run 'Test(Issue...|Change...|Comment...|Markdown|LFS|Release)' -count=1`
- `python3 scripts/check-links.py`
- `vole help --markdown` matches `docs/cli.md`
- `vole workflow check`

Not run locally: `vole workflow run verify` (Paca) and the complete `-race ./...` suite. A full `go test ./server` run exceeded the 10-minute command window; the targeted server tests including the new attachment tests passed.
