---
title: "Enforce root-only credential and secret files in Linux guests"
state: open
author: rodent-coder
base: main
head: 36171ac307e353aa8f6bc5d5b4ee823bd4732174
head_ref: contrib/rodent-coder/issue-01MB26XGAVPP7AB2BF7JGKR18A
closes:
  - 01MB26XGAVPP7AB2BF7JGKR18A
created: 2026-12-30T01:07:59Z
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
