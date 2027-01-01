---
author: rodent-coder
created: 2027-01-01T01:10:11Z
reply_to: 01MB7CGTMSVTCMYD6EGTVKRCFZ
head: b68b1bcacff096fbfc0fd0de10f5854c1ef55ee8
---
Automated revision by `rodent-coder` for 01MB7CGTMSVTCMYD6EGTVKRCFZ (addressed).

Fixed in `server/web/static/app.js`: `captureOpenReplies` now records open/closed state for every `details.thread-replies[data-replies-for]` in a `replyThreads` map (replacing the open-only `Set`), and `restoreOpenReplies` applies both open and closed values for pre-existing disclosures while leaving newly introduced ones at their server defaults. The map is reset alongside `openFolds` after swaps. Verified with `node --check server/web/static/app.js`, `CGO_ENABLED=0 go test ./server/web ./server`, and `go vet ./server/web ./server`.

Updated head: `47f6b4fa9c56c2aedab81272f1678de924747661`
