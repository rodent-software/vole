---
title: "Compact review comment headers and remove duplicate context"
state: merged
author: keenan
base: main
head: c8fef28e7c0f808c7b46a7272adf69ccc342e317
head_ref: compact-comments
closes:
  - 01MB972E0CVSV7CFAAGB27P4JK
created: 2027-01-01T18:09:46Z
merged_base: dc59b245c973ea991e9e926f34ef97930af780db
merged_head: c8fef28e7c0f808c7b46a7272adf69ccc342e317
merged_by: keenan
merged_at: 2027-01-01T18:10:05Z
---
Reduce review comment clutter by showing one resolved indicator per finding, moving anchor links into the comment and finding headers, and removing the duplicate snippet header. Move review head/base, revision state, time, and actions into the review card header while keeping the decision note compact.

Verification: go vet ./server/web ./server, go test ./server/web ./server, vole workflow check, and CGO_ENABLED=0 go test ./... (only the two existing environment-related cmd/vole remote-resolution tests fail).
