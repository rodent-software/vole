# Quickstart

Create a local Vole instance, push a first commit, and open an issue. You need an
installed `vole`, Git configured with your author name and email, and an SSH
public key. Start in an empty workspace and follow the steps in order.

## 1. Create an instance

An instance is a configuration file and a data directory:

```sh
mkdir forge
cd forge
vole admin init --dir .
```

Vole writes `vole.toml` and `data/`. The configuration uses absolute paths, so
you can return to this directory and start the server later.

Commands find `./vole.toml` automatically. If you initialize the instance
somewhere else, pass `--config <path>` or set `VOLE_CONFIG`; see
[Which config Vole reads](configuration.md#which-config-vole-reads).

## 2. Create your account

Register the SSH key you will use for Git:

```sh
vole admin account create you --key ~/.ssh/id_ed25519.pub
```

Replace `you` with an account name and the key path if yours differs. The output
names the account and key fingerprint:

```text
you
key SHA256:<fingerprint>
```

To create a browser-only account instead, omit `--key`. Vole then prints a
one-time passkey enrollment token, or an enrollment link when `public_url` is
configured. You do not need that account for this quickstart.

## 3. Create a repository

```sh
vole admin repo create demo
```

The repository starts private. Grant your account access before cloning; `admin`
lets you push to `main` and manage the repository:

```sh
vole admin acl set-role demo you admin
```

To also allow anonymous reads, publish it:

```sh
vole admin acl set-default-role demo read
```

Skip the publish step if you want `demo` to remain private. Creating it with
`--visibility public` makes it readable by anyone from the start; push access is
still a role.

## 4. Start the server

From the instance directory, run:

```sh
vole serve
```

Leave this process running and open a second terminal. The default listeners
are:

- `127.0.0.1:2222` for authenticated Git over SSH;
- `127.0.0.1:8080` for the web interface and read-only Git over HTTP.

Both listeners use loopback, so other machines cannot connect to this local
instance.

Port 2222 is deliberate here. A deployed instance can put the system sshd in front
so no clone URL carries a port ([Put sshd in front of
Vole](deploy/index.md#put-sshd-in-front-of-vole)), but that is a change to the
host's sshd, and a development instance should not need one.

## 5. Clone and push

From a workspace in the second terminal:

```sh
git clone ssh://git@127.0.0.1:2222/demo.git
cd demo
```

The repository is empty. Create a commit on `main` and push it:

```sh
printf '# demo\n' > README.md
git add README.md
git commit -m "Start the repository"
git branch -M main
git push -u origin main
```

Confirm which account and role your SSH key has on this repository:

```sh
vole whoami
vole whoami --role
```

```text
you
admin
```

## 6. Open an issue

Run this from the clone:

```sh
vole issue new --title "Write the introduction" \
  -m "Explain what a new reader can do with demo."
vole issue list --format '%(number) %(state) %(author) %(title)'
```

```text
#1 open you Write the introduction
```

The CLI writes the issue to the repository's `vole` branch and pushes it over
SSH. Inspect both source and issue history with:

```sh
git log --all --oneline -3
```

A clone therefore contains the issue as well as the code. [Issues](issues.md)
explains identifiers, comments, and triage.

## Enable browser sign-in

This local server allows anonymous reads, but browser sign-in is disabled.
Passkeys require an HTTPS `public_url`, so the startup log reports `browser login
disabled` for this configuration.

To use browser writes, deploy Vole behind HTTPS and enroll a passkey:

1. [Deploy a server](deploy/index.md) or
   [enable automatic HTTPS](configuration.md#automatic-https-with-acme).
2. [Create an enrollment link](accounts-and-access.md#browser-sign-in).
3. Open that link and register the passkey.

## Next

- [Change requests](change-requests.md) — propose and review the next commit.
- [Workflows](workflows.md) — test every push in a container.
- [Operations](operations.md#back-up-an-instance) — back up an instance before
  relying on it.
