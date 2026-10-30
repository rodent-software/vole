---
author: keenan
created: 2026-10-30T16:26:19Z
reply_to: ""
---
This issue is now a tracking issue. Its seven bullets became thirteen issues that
each fit in one change request, filed in dependency order.

**Supply chain**

- #93 P2: Publish a software bill of materials with each release
- #94 P2: Sign release artifacts and document how to verify them
- #95 P2: Check dependency licences and show dependency changes to reviewers

**Fuzzing**

- #96 P2: Fuzz the SSH command parser, Git HTTP routing, and the LFS pkt-line parser
- #97 P2: Fuzz the metadata and workflow parsers
- #98 P2: Fuzz the path validators and the Markdown sanitizer

**Load and soak**

- #99 P2: Add a load-test harness that runs against a real instance
- #100 P2: Load the anonymous read path — depends on #99
- #101 P2: Load the paths that cost the server work: sign-in and uploads — depends on #99
- #102 P2: Soak a staging instance and record bounded memory, file descriptors, and processes — depends on #99

**Observability, recovery, response**

- #103 P2: Emit security events in one shape and document the alerts to wire up
- #104 P2: Run a restore-from-backup drill and record it
- #105 P2: Write the incident response runbook

Two notes on the split:

- The fuzzers are three issues, not one, because each is a separate parser family
  with its own assertions, and each lands as its own change request. They stay
  cheap on a normal push: the seed corpus runs under `go test ./...`, and only the
  longer budget is a separate command.
- The load work is one harness (#99) and three users of it. The harness is the
  change request that has to be right; the others add scenarios and record
  numbers, and both read-path and soak numbers are what #1's definition of done
  asks for.

The one bullet that does not fit a change request is the external review of runner
isolation and the WebAuthn/session flow. It is an engagement rather than a code
change, so it stays on this issue: it is done when the report is triaged into
issues, not when a branch lands.

The three bullets about alerts are now one issue (#103) that emits the events and
documents the alerts together, because the field names and the alert table have to
agree, and splitting them is how they drift.

Suggested order: #93 and #95 first (the release workflow is already the place
both touch), then the fuzzers while they are cheap, then #99 as the larger piece,
then the load and soak issues, then the recovery and response writing, which need
no code.
