---
title: "Show more review comment context by default"
state: merged
author: keenan
base: main
head: dc59b245c973ea991e9e926f34ef97930af780db
head_ref: review-comment-visibility
closes:
  - 01MB96FEVZXN6731DYXSCB549T
created: 2027-01-01T17:59:25Z
merged_base: 80862c392316e6536725df1fb27bb866e3c2f39e
merged_head: dc59b245c973ea991e9e926f34ef97930af780db
merged_by: keenan
merged_at: 2027-01-01T17:59:39Z
---
The review comment UI over-collapsed current threads. Current-head review cards and findings now render as always-visible sections, while older and superseded reviews remain collapsed with a useful body excerpt. Replies show directly in conversation; inline Files threads show up to two replies in full and, when longer, fold earlier replies while keeping the latest visible. Code snippets now show a compact three-line inline excerpt with only the extra context behind a disclosure.

Verification: go vet ./server/web ./server, go test ./server/web ./server, and vole workflow check pass. CGO_ENABLED=0 go test ./... passes all packages except the two cmd/vole workflow remote-resolution tests that fail because the sandbox SSH wrapper rejects the GitHub factory probe.
