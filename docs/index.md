# Vole

Vole is a forge that lives in your Git repo. It is for developers and small teams
who want their repository to keep working even when someone else's cloud does not.

## The one idea

The tracker, the reviews, and the releases are not rows in somebody's database.
They are files in a branch called `vole` in the repository itself:

```text
issues/<ulid>/issue.md
issues/<ulid>/comments/<ulid>.md
changes/<ulid>/change.md
changes/<ulid>/approvals/<account>.md
releases/<tag>/<artifact>
```

The web forms and commands such as `vole issue new` write those files, and every
write moves the branch. A clone therefore carries the code, the issues, the
reviews, and the release notes together, and the history of that branch is the
history of every issue and approval. There is nothing to export, and a server that
is gone takes nothing with it.

The rest follows from that. Vole is one binary, one directory of state, no
database server, and no object store. Accounts, keys, and access rules are the
only local settings, and they are small ([Architecture](architecture.md) lists
every file).

## What it is not

Vole is built for one team on one server. It does not support multiple tenants,
federation between instances, custom domains with automatic certificates, or
horizontal scaling, and it is in an early preview. Read
[Architecture](architecture.md) before you trust it with anything you cannot lose.

## Where to start

**Try it on your machine.** [Install](install.md) gets you a `vole` binary, and
[Quickstart](quickstart.md) takes it to a repository you can clone in about five
minutes. If you have never used Vole, this is the page to read first.

**Put it on a server for a team.** [Deploying](deploy/index.md) covers one machine
that configures itself on first boot, from any provider that accepts user data.

**Understand the trust model.** [Architecture](architecture.md) explains what a
credential proves, where state lives, and why Git is the database.

**Work on Vole itself.** `DEVELOPMENT.md` and `CONTRIBUTING.md` at the repository
root build, test, and submit changes; [Conventions](conventions.md) is the shared
vocabulary.

Once it runs, pick the page that matches what you are doing. The guides are
grouped three ways — the everyday loop, running an instance, and the reference you
look things up in — and each page opens with what it is for; the documentation
site's contents lists them all in order.
