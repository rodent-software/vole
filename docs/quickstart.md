# Quickstart

This takes an installed `vole` to a repository you can clone, in about five
minutes. If you have not installed it yet, do that first: [Install](install.md).

The whole page is one path, so work down it in order. Each step prints what it
did; nothing is silent.

## 1. Create an instance

An instance is a configuration file and a directory of state. Pick a directory
for it and let Vole create both:

```sh
mkdir forge
cd forge
vole admin init --dir .
```

```text
vole.toml          settings
data/users.db      accounts, SSH keys, access rules, and locks
data/repos/        your Git repositories
data/audit.log     a record of privileged actions
```

`vole admin init` writes an absolute path into `vole.toml`, so you can start Vole
from another directory later. If you initialise into `~/.vole`, commands run from
anywhere find that instance. For any other location, pass `--config` or set
`VOLE_CONFIG` (see [Configuration](configuration.md#which-config-vole-reads)).

## 2. Create your account

An account is always created with a credential — an SSH key, or a passkey
enrollment link — never as a bare name, so a name cannot be claimed by somebody
who cannot sign in. For Git, an SSH key is the one you want:

```sh
vole admin account create you --key ~/.ssh/id_ed25519.pub
```

Use `vole admin account add-key` later to attach more keys. The name is permanent,
and a contributor's branches live under `refs/heads/contrib/<name>/`.

## 3. Create a repository

```sh
vole admin repo create --owner you demo
```

You are its admin, because you are its owner. New repositories are private: the
web page and the anonymous clone URL stay unreadable until you say otherwise.

```sh
vole admin acl set-default-role demo read
```

That makes `demo` publicly readable. Skip it if the repository should stay
private; the SSH clone below works either way.

## 4. Start the server

```sh
vole serve
```

Leave it running and open a second terminal. By default Vole listens on:

- `127.0.0.1:2222` for SSH, which is how you push and authenticate.
- `127.0.0.1:8080` for the web interface and anonymous cloning. Reads are open
  to everyone; writes need a passkey session.

Both are bound to loopback, which is what you want on a laptop. For a machine
other people reach, see [Deploying](deploy/index.md).

## 5. Clone and push

```sh
git clone ssh://git@127.0.0.1:2222/demo.git
cd demo
```

The clone is read and write, using the key you registered. (The web interface
serves the same repository read-only at `http://127.0.0.1:8080/demo.git`, with no
credentials; you do not need it for this walkthrough.)

The new repository is empty, so make the first commit and push it:

```sh
echo "# demo" > README.md
git add README.md
git commit -m "Start the repository"
git push -u origin HEAD
```

`HEAD` is the branch you are on; Vole names it from the push. Then confirm which
account your key resolved to, and the role it holds here:

```sh
vole whoami
vole whoami --role
```

## 6. Open an issue

Issues are written to the repository's `vole` branch, so this works from the same
clone, over the same key:

```sh
vole issue new --title "Docs are blank" -m "The index page renders nothing."
vole issue list
git log --all --oneline -3
```

The last command shows it: the issue is a commit of its own, not a row somewhere
else. The branch is called `vole`, and the CLI keeps it in your clone.

## 7. The browser comes next

The web interface serves reads to everyone, but signing in needs a passkey, and a
passkey needs HTTPS. On a loopback instance with no `public_url`, Vole starts with
browser sign-in disabled — that is deliberate, and it is why this page stops at the
command line.

When you give the instance a name and a certificate, sign-in turns on:

- [Deploying](deploy/index.md) puts an instance behind HTTPS on a server.
- [Configuration § Automatic HTTPS with ACME](configuration.md#automatic-https-with-acme)
  enables it on an existing one.
- [Accounts and access](accounts-and-access.md) issues the enrollment link that
  registers the first passkey.

## Where to go next

- [Accounts and access](accounts-and-access.md) — more accounts, roles, and administration from another machine.
- [Issues](issues.md) and [Change requests](change-requests.md) — the everyday loop.
- [Workflows](workflows.md) and [Runners](runner.md) — run CI.
- [Sites](sites.md) — publish a website from a branch.
- [Configuration](configuration.md) — change addresses, limits, and the public URL.
- [Operations](operations.md) — back the instance up. Do this before you rely on it.
