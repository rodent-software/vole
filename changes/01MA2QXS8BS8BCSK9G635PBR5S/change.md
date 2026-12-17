---
title: "client: quote host-key arguments in GIT_SSH_COMMAND"
state: merged
author: keenan
base: main
head: c0eabba8d0fb7a9c14342ccc3f87b2c02aa91c75
head_ref: fix/windows-known-hosts-quoting
created: 2026-12-17T19:33:35Z
merged_base: 2a8b76b1bf2f8ea5054e362bb55771cb6e11d45a
merged_head: 98ff429f571ac30e25ba7118f91e289b20648d56
merged_by: keenan
merged_at: 2026-12-17T20:50:08Z
---
Git executes GIT_SSH_COMMAND through a shell. The host-key options were joined into that string unquoted, so a Windows --known-hosts path such as C:\Users\ci\.ssh\known_hosts had its backslashes consumed as shell escapes and ssh reported no known host key. Paths with spaces or single quotes broke the same way.

Shell-quote the generated host-key arguments before joining them into GIT_SSH_COMMAND, and cover Windows-style, spaced, and quoted paths in the client tests. The direct SSHCommand argv path is unchanged.
