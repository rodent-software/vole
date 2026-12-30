---
title: "Enforce and test root-only credential and secret files in Linux job guests"
state: closed
author: keenan
created: 2026-12-30T00:52:02Z
labels:
  - agent
  - software-factory
assignees:
  - rodent-coder
---
To support sandboxing the agent process inside a job VM, Vole must guarantee that Linux job credentials and secrets are not readable by unprivileged processes in the same guest.

Scope:
- Define and enforce the Linux guest contract: `/run/vole/id_bot` is `root:root` mode `0600`; `/tmp/vole-secrets.env` is `root:root` and root-only; `/run/vole` cannot expose the credential to a non-root user (prefer `root:root` `0700`); `known_hosts` may remain readable.
- Verify the host-to-guest copy/mount path preserves those permissions (Paca secret staging, run directory copy-in, etc.). Fix Vole-side handling or add explicit guest setup/chmod if needed; if Paca has a defect, document it clearly and add a failing/guarded test or follow-up note rather than masking it.
- Add a test proving an unprivileged uid (for example the image's `ci` user or uid 65534) cannot read the credential key or secrets file in a Linux guest while a root workflow step still can. Keep existing jobs and platforms working.
- Document the contract for image authors and sandboxing wrappers.
