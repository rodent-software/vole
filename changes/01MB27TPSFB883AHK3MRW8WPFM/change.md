---
title: "Enforce root-only credential and secret files in Linux guests"
state: merged
author: rodent-coder
base: main
head: 2f5725e3b189d6bafbe41641f04e27e1df79f024
head_ref: contrib/rodent-coder/issue-01MB26XGAVPP7AB2BF7JGKR18A
closes:
  - 01MB26XGAVPP7AB2BF7JGKR18A
created: 2026-12-30T01:07:59Z
merged_base: 94d0d82958ea3c4b3e69fa1107066d5221335a3b
merged_head: e470b8600b3185ee6583099e4d5d67253ef859a4
merged_by: keenan
merged_at: 2026-12-30T06:25:51Z
---
## Summary

- Run a Linux-only root setup step after `paca create` and before any workflow step.
- Localize `/run/vole` and `/tmp/vole-secrets.env` to guest-owned storage, unmount Paca's host-backed run and secret shares, and remove `/paca/secrets`.
- Enforce `root:root` ownership and modes: `/run/vole` `0700`, `id_bot` `0600`, `event.json` `0600`, `known_hosts` `0644`, and `/tmp/vole-secrets.env` `0600`.
- Fail and remove the guest if hardening fails; leave macOS and Windows guests unchanged.
- Add tests for Linux hardening, failure cleanup, non-Linux behavior, and uid-65534 unreadability versus root readability.
- Document the contract for image authors and sandboxing wrappers.

## Why

Paca exposes host-backed shares with the runner account's uid/mode rather than mapping them to guest root, so a guest uid that matches the runner uid could read the credential or secret staging. The guest root cannot chown host-backed files, so Vole copies them into guest-local storage and detaches the shares before steps start.
