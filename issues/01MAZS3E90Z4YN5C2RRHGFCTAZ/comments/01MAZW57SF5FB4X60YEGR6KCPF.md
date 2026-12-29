---
author: keenan
created: 2026-12-29T03:05:32Z
reply_to: ""
---
Another occurrence of `TestFrontDoorSocketIsPrivateAndReplaceable`:

- Run `01MAZVCZVRKGMF9JV2ETBQ2CT8` (verify, branch `ci/update-factory-pin`, commit `a90f620e`) failed at 2026-12-29 03:02 UTC:
  ```
  --- FAIL: TestFrontDoorSocketIsPrivateAndReplaceable (0.00s)
      frontdoor_test.go:103: a stale socket was not replaced: ssh socket /tmp/vole-fd-244953447/ssh.sock is in use by another vole serve
  ```
- Requeued as another attempt after the failure.
