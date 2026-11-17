---
title: "Bind a session token to the connection, not to a field order"
state: merged
author: keenan
base: main
head: 16a92c6f424836fdaf267be21e6acff022655300
head_ref: ssh-frontdoor-endpoint-order
closes:
  - 01M7NV36B4G57H2H4XAGRP6N76
created: 2026-11-17T22:47:48Z
merged_base: bca53bdad334204063f07158d6885e22c5eb69ff
merged_head: 16a92c6f424836fdaf267be21e6acff022655300
merged_by: keenan
merged_at: 2026-11-17T22:53:55Z
---
## Why

Found while cutting the forge over to the front door: every valid session was refused, so pushes were down. #313 has the evidence and the analysis; this is the fix.

## The bug

`NormalizeClient` reduced both `%C` and `SSH_CONNECTION` to their first two fields. They are the same four values in **opposite order**, so it compared a server address with a client address and no token could ever match:

```
%C              -> <server> <server port> <client> <client port>
SSH_CONNECTION  -> <client> <client port> <server> <server port>
```

`sshd_config(5)` on the same host documents `%C` in the second order, which the binary does not follow, so neither order can be assumed.

## The fix

Sort the four values. The binding then depends on what identifies the connection — addresses and ports, which both sides agree on — and not on an order that is neither documented consistently nor stable.

Fewer than four values is now refused. A host whose sshd reports a different shape fails closed at mint time, in sshd's log, instead of weakening the check to two fields that may be the wrong two.

## Why nothing caught it

Every existing test fed one string to both sides — a consistent assumption is not a test of the assumption. `TestNormalizeClientIgnoresTheOrderOfTheFourValues` uses the exact pair captured from the host, and `TestNormalizeClientNeedsAllFourEndpoints` covers the shapes that must be refused. The first test also pins that a different client port does not canonicalize to the same value, so the binding is still a binding.

## Verification

- `gofmt -l .` clean; `go vet ./...`, `go build ./...` clean.
- `CGO_ENABLED=1 go test -tags sqlite_fts5 -race -count=1 ./...` — pass.
- `./vole workflow run verify` — see the check on this request.

Deploy status: the forge is back on `ssh_listen = "tcp"` (2222) with the new package installed, and the runner is untouched. After this lands I will rebuild from `main`, redo the cutover, and update the runner's `--remote` and `known_hosts`.

Closes #313.
