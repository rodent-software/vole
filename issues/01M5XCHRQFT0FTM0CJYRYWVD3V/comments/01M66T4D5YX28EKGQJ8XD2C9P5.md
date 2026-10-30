---
author: keenan
created: 2026-10-30T16:26:20Z
reply_to: ""
---
Status check before breaking this down further: every child issue in the plan
below is closed, and each was closed by a merged change request.

- #2 toolchain and vulnerability scanning — merged
- #3 read-path bounds — merged
- #4 Git HTTP and server limits — merged
- #5 SSH availability and host keys — merged
- #6 audit log trust — merged
- #7 configuration and `dev_login` — merged
- #8 deployment file modes and service unit — merged
- #9 auth, sessions, and invite tokens — merged
- #10 ACL races and approval durability — merged
- #11 CI runner trust boundary — merged
- #12 web transport, URL generation, and CSP — merged
- #13 quotas and abuse controls — merged

So this issue is not large any more; the checklist above is stale, and it is
stale in the other direction too — the `- [ ]` boxes were never ticked.

Of the five definition-of-done lines, three are evidenced by the workflows in the
repository: `govulncheck` runs in `verify` and again on a tag, `go vet` and
`go test -race` run in `verify`, and the fixes that landed carried regression
tests. Two have nothing behind them:

- **Staging soak and load tests** showing bounded memory, file descriptors, and
  process counts. There is no way to produce those numbers today. Tracked as #99
  (harness), #100 and #101 (scenarios), and #102 (the soak itself, which is the
  line this issue asks for).
- **The deployment runbook's incident response part.** `docs/operations.md`
  covers TLS, the firewall, backups, and shipping the audit log off the host. It
  says nothing about what to do after a compromise. Tracked as #105, with #104 as
  the restore drill that keeps the backup half honest.

Those four issues are also the last of #14, so the two tracking issues now share
their tail rather than duplicating it.

Proposal: keep this issue open only for #102 and #105, then close it. If that is
right, the body should be rewritten to match — the P0 and P1 checklists ticked,
the P2 line pointing at #14, and the definition of done reduced to those two
links. I have not edited the body; say the word and I will.
