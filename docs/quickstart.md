# Quickstart

Create a local Vole instance, push a commit, and open an issue. By the end, you
will have a running forge and a clone that contains both source and issue
history.

## Before you start

You need:

- [Vole installed](install.md), with `vole version` printing a version;
- Git configured with your author name and email;
- an SSH key for Git access.

If you do not have an SSH key, create one and accept the default file location:

```sh
ssh-keygen -t ed25519
```

Start in an empty workspace. You will create a `forge/` directory for the server
and a `demo/` clone beside it. The examples use the account name `you`; replace
that name and the SSH key path if yours differs.

## 1. Create the instance

Create the instance and change into its directory:

```sh
mkdir forge
cd forge
vole admin init --dir .
```

Vole writes `vole.toml` and `data/`, then prints:

```text
initialised in <workspace>/forge
```

An instance is just this configuration and data directory. Stay in `forge/` for
the next three steps so Vole finds `./vole.toml` automatically.

## 2. Create your account

Register the SSH key you will use for Git:

```sh
vole admin account create you --key ~/.ssh/id_ed25519.pub
```

The output confirms the account and key:

```text
you
key SHA256:<fingerprint>
```

## 3. Create a repository

Create `demo` and grant your account repository-admin access:

```sh
vole admin repo create demo
vole admin acl set-role demo you admin
```

New repositories are private. Repository admin access lets you push `main`,
manage access, and administer this repository without making you an instance
administrator.

!!! tip "Optional: allow anonymous reads"
    Run `vole admin acl set-default-role demo reader` if you want to browse `demo`
    without signing in. This quickstart listens only on loopback, so other
    machines still cannot connect. Skip this command to keep `demo` private.

## 4. Start the server

In the same `forge/` directory, run:

```sh
vole serve
```

Leave this process running. Vole now listens on:

- `127.0.0.1:2222` for authenticated Git over SSH;
- `127.0.0.1:8080` for the web interface and read-only Git over HTTP.

These loopback addresses make the instance available only on this machine. If
you allowed anonymous reads, open <http://127.0.0.1:8080/demo> after pushing the
first commit to see the repository in your browser.

Browser sign-in needs an HTTPS `public_url` and a passkey, so this local
configuration keeps it disabled. Use the CLI for this quickstart;
[Deploy on Linux](deploy/linux.md) covers browser sign-in for a deployed forge.

## 5. Clone and push

Open a second terminal in the original workspace, beside `forge/`. Clone the
empty repository and enter it:

```sh
git clone ssh://git@127.0.0.1:2222/demo.git
cd demo
```

If SSH asks whether to trust the local host key, answer `yes`. Git also warns
that the repository is empty; that is expected.

Create the first commit on `main` and push it:

```sh
git branch -M main
printf '# demo\n' > README.md
git add README.md
git commit -m "Start the repository"
git push -u origin main
```

Confirm which account and repository role your SSH key has:

```sh
vole whoami
vole whoami --role
```

```text
you
admin
```

## 6. Open an issue

Run the Vole CLI from the clone:

```sh
vole issue new --title "Write the introduction" \
  -m "Explain what a new reader can do with demo."
vole issue list --format '%(number) %(state) %(author) %(title)'
```

The issue list shows your first issue:

```text
#1 open you Write the introduction
```

The CLI writes the issue to the repository's `vole` branch and pushes it over
SSH. List the remote branches to see the two histories:

```sh
git branch -r
```

```text
  origin/main
  origin/vole
```

`origin/main` contains the README commit. `origin/vole` contains the issue. Both
are part of the same clone.

## 7. Stop the server and read the issue offline

Return to the server terminal and press `Ctrl+C`. Then, from the `demo/` clone,
read the issue without the server:

```sh
vole issue show 1
```

This works because the clone carries Vole's collaboration history as well as the
source. Writes still need the server and your SSH identity.

Your instance remains in `forge/`. To start it again later, run this from the
`demo/` directory:

```sh
cd ../forge
vole serve
```

## Next

- [Issues](issues.md) — discuss, assign, label, and close work.
- [Change requests](change-requests.md) — propose and review the next commit.
- [Workflows](workflows.md) — test every push in a container.
- [Deploy on Linux](deploy/linux.md) — run a shared forge with HTTPS and browser
  sign-in.
- [Deploy in Docker](deploy/docker.md) — run the forge server in a container.
