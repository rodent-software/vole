---
title: "P1: The front door refuses every session because %C and SSH_CONNECTION are in opposite order"
state: closed
author: keenan
created: 2026-11-17T22:47:27Z
labels:
  - bug
  - deployment
  - p1
---
The front door refuses every valid session on a real sshd, so pushes fail immediately after the cutover. Found while deploying `main` (`bca53bd`) to the forge today; rolled back to the built-in listener on 2222 to restore pushes.

## Symptom

`ssh git@host` with a registered key authenticates, sshd runs the forced command, and the service refuses it:

```
$ ssh git@rodent.software true
vole: no session: the token is unknown, spent, expired, or was minted for another connection
```

`/var/log/auth.log` shows the key was accepted, so the roster lookup, the mint, and the forced command all work. Only the token's connection check fails.

## Cause

The token is bound to the connection it was minted for. `vole ssh-authorized-keys` stores the connection from sshd's `%C` token; `vole ssh-exec` sends `SSH_CONNECTION`; the service compares the two strings after `NormalizeClient` reduced each to its first two fields.

The two strings are the same four values **in opposite order**. Captured from the same host (OpenSSH 9.6p1, Ubuntu 24.04):

```
%C              -> 159.203.28.66 22 97.120.120.103 58036     # server, server port, client, client port
SSH_CONNECTION  -> 97.120.120.103 58036 159.203.28.66 22     # client, client port, server, server port
```

`sshd_config(5)` on that host documents `%C` as "client address, client port number, server address, and server port number", which is the second order, so the page cannot be relied on either. Taking the first two fields therefore compared a server address with a client address, and no token could ever match.

## Why the tests missed it

Every test fed the same string to both sides: the front-door tests minted with `203.0.113.5 4242 192.0.2.10 22` and presented `203.0.113.5 4242 192.0.2.10 22`. A consistent assumption is not a test of the assumption. Nothing exercised the two real formats against each other because only a real sshd produces `%C`.

## Fix

`NormalizeClient` canonicalizes the four values by sorting them, so the binding depends on the values that identify the connection — where both sides agree — and not on an order that is neither documented consistently nor stable. A caller with fewer than four values is refused, so a format change fails closed rather than weakening the check to two fields.

The regression test uses the exact pair of strings captured above, and pins that a different client port does not canonicalize to the same value.

## Deploy note

The forge is back on `ssh_listen = "tcp"` / 2222 until this lands. The runner was not touched and is still on 2222.
