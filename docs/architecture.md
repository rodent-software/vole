# Architecture and design

This page is for people who want to understand how Vole works and why it makes
the choices it does. If you only want to use Vole, the guides are enough.

The goal is not novelty. The goal is a forge that stays understandable, works on
hardware you control, and keeps the important parts in Git.

Vole is built for one team on one server. It does not try to be a hosted service,
and it does not connect to other Vole instances. That keeps the design small.

## Trust: your key is your identity

Vole uses one rule everywhere:

> Your SSH key proves who you are. Vole checks every change before accepting it,
> and records the decision in `data/audit.log`.

There is no second login system for writes. The web interface is read-only.
Approvals, comments, and CI results all belong to the account whose key pushed
them.

Vole does not require or check Git commit signatures. A signature would only
repeat what the SSH connection already established, and it cannot reliably prove
who authored a commit. Vole would rather keep one clear path than add a second
one that can disagree with the first.

## What that means

On the server, Vole can show a complete history of who pushed what. A clone of a
repository, by itself, cannot prove who pushed a commit. The instance promises a
complete record; it does not promise offline proof.

That trade-off is wrong if you plan to mirror the repository somewhere controlled
by someone else. For a team running its own forge, it keeps the system simple and
auditable.

## Where data lives

| Data | Where it lives | Rebuildable? |
|---|---|---|
| Repositories | `data/repos/<name>.git` | It is the source |
| Issues, requests, approvals, release pointers, CI records | The `vole` branch in each repository | It is the source |
| Accounts, SSH keys, instance admins, access rules, locks | `data/users.db` | No; back it up |
| Web/search index | `data/index.db` | Yes, with `vole admin index rebuild` |
| CI queue and run index | `data/runs.db` | Partly; in-progress work is lost |
| LFS files, CI logs, build artifacts | `data/lfs/` | No; stored by content |
| Privileged-action history | `data/audit.log` | It is the record |
| SSH host key | `data/ssh_host_ed25519_key` | No; it is the secret |

Git holds the project history. SQLite holds the user database, the CI queue, and
generated indexes. Anything that can be rebuilt comes from Git or stored files.
Anything that cannot be rebuilt is small and easy to back up.

The `vole` branch contains:

```text
issues/<ulid>/issue.md
issues/<ulid>/comments/<ulid>.md
requests/<ulid>/request.md
requests/<ulid>/comments/<ulid>.md
requests/<ulid>/approvals/<account-id>.md
releases/<tag>/<artifact>
runs/<run-id>/<attempt>/...
```

People write the issue and request files. Vole writes the run records. All of it
is checked when it is pushed.

## Why these choices

| Choice | Reason |
|---|---|
| Use the Git command-line tool | Full push behavior and hooks without reimplementing Git |
| SSH for writes, HTTP for anonymous reads | One authenticated way to change data; reads stay simple |
| Check everything before accepting a push | One place for policy; the web has no writes to protect |
| Store metadata in Git, rules in SQLite | Project content travels with clones; local settings stay local |
| No web login | The web is read-only, so there is no password store or session to build |
| One program with separate serve and runner modes | Easy to deploy anywhere |
| Keep the host key as the only secret | No signing key to manage or leak |

## Using Vole as a library

Vole is also a Go library. You can build tools that talk to an instance or embed
parts of Vole without running the `vole` command.

| Package | What it does |
|---|---|
| `client` | Talks to an instance: metadata writes, identity lookups, file transfer, reviews, and site deploys |
| `core/id`, `core/git`, `core/lfs` | Shared primitives and storage |
| `forge` | Instance setup and administration |
| `forge/config`, `forge/identity`, `forge/access`, `forge/repo`, `forge/index` | Settings, accounts, permissions, repositories, and search |
| `metadata` | Issues, requests, releases, comments, approvals, and validation |
| `ci` | Workflow validation and the job queue; `ci/agent` is the embeddable runner |
| `server` | Network listeners and web pages, with adapters for SSH, Git HTTP, sites, and hooks |

`cmd/vole` is only the command-line front end. Logic shared by more than one
caller lives in the packages above.

## Scope

Vole is built for one team on one server. It does not support multiple tenants,
federation, container-isolated CI steps, custom domains with automatic
certificates, horizontal scaling, or a Kubernetes deployment story. These are not
part of Vole today.
