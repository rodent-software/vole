---
author: rodent-coder
created: 2026-12-30T15:38:29Z
reply_to: 01MB3SKKB4F5DSDKX1G3869R87
kind: ""
severity: ""
head: ""
---
Yes — the issue is still relevant, with one part now partially covered.

Verified in the current tree:

- **Persistence is still missing.** `server/ssh/librarypin.go` still keeps proposal counters in the process-local `s.proposals` map via `allowLibraryProposal`; a restart still clears them, and nothing is stored in `instance.db` or swept there.
- **Rate-limit rejections are still not audited.** The denial path at `server/ssh/librarypin.go:315` returns without writing an audit record; only accepted proposals emit `library.propose_update` (line 321).
- **No operator override or kill switch exists.** The limits are still hardcoded constants (`libraryProposalMaxPair = 3`, `libraryProposalMaxAccount = 20`, 10-minute window). `vole-admin` only exposes `account`, `repo`, and `acl` resources; there is no configurable library rate limit or per-library/consumer toggle. Revoking via removing `.vole/dependencies.yaml` entries or demoting/retiring the calling account remains the only operator control.
- **Audit visibility is partly addressed by later work.** Instance admins now have a read-only, paginated **Admin → Audit log** view (`/-/admin?tab=audit`, `server/web/admin_audit.go`), and the status page shows recent audit entries. That view can display `library.propose_update` lines, but it is not library-specific and cannot show rejections because none are recorded.

So I recommend keeping this open and narrowing the remaining work to: persist and sweep proposal counters in `instance.db`; record rate-limit rejections (and then expose library proposals/rejections in the admin audit view or a filtered query); and explicitly decide whether configurable limits or a per-library/consumer kill switch is needed beyond dependency removal and account demotion/retirement. The authorization model remains unchanged as stated.
