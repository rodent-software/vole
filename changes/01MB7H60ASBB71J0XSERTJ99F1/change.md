---
title: "Polish inline review threads and review comment composer"
state: merged
author: keenan
base: main
head: 80862c392316e6536725df1fb27bb866e3c2f39e
head_ref: review-inline-ux
closes:
  - 01MB7H58X30SF2V44F5CQ55D1E
created: 2027-01-01T02:27:38Z
merged_base: 805ea51bf8da526ae93a527db158fa4c9457a32e
merged_head: 80862c392316e6536725df1fb27bb866e3c2f39e
merged_by: keenan
merged_at: 2027-01-01T02:27:56Z
---
Keep inline review threads compact on the Changes tab: current threads no longer repeat the diff snippet or anchor label, and replies stay folded by default. Remove outdated threads from the diff view entirely while keeping the file header count. Simplify the inline review composer by dropping the card wrapper, file/line header, and staging hint, and placing Cancel beside Add to review.

Verification: go test ./server/web, go vet ./server/web ./server, and vole workflow check pass. CGO_ENABLED=0 go test ./... passes all packages except two cmd/vole workflow remote-resolution tests whose SSH wrapper rejects the factory/library probe in this environment.
