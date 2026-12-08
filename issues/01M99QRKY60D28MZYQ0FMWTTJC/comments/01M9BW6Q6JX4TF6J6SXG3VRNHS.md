---
author: keenan
created: 2026-12-08T22:25:50Z
reply_to: ""
---
The implementation is open as #459: platform/architecture in the workflow, run record, lease and executor; a runner advertises the pairs its executor can boot and `--guest` overrides them; platform-shaped `runs-on` labels are rejected with a migration message.

Two rollout constraints remain:

- The instance's installed `vole` is the released build, and its pre-receive hook does not know `platform:`/`architecture:`, so #459 leaves `.vole/workflows` unchanged. The three-workflow migration is prepared on the local `platform-and-architecture-workflows` branch and must be pushed after the instance and runners are upgraded. That branch closes this issue.
- The runner that served the last `verify` run still says `via podman`, so main's verify is already erroring on the image-file `from:` paca reference (a459872). #459's verify cannot go green until that runner is upgraded.

Local verification on #459: `go test -race -count=1 ./...`, `go vet ./...`, the deploy/link/install checks, and the generated CLI reference all pass.
