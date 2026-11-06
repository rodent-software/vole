# Vole

**A small but mighty software forge that lives in your Git repository.**

Vole is for developers who value ownership, simplicity, and resilience over feature
count. Code, issues, change requests, approvals, and releases live in Git. CI
history lives in the instance's database. Runners run where you put them. There is
no control plane in a data center you do not own.

## Why Vole

- **Your repository survives outages.** Issues, reviews, approvals, and releases
  clone with the code, so the work that belongs to the repository is not trapped
  in a vendor's database. CI history stays on your instance and is backed up with
  it. When a hosting service goes down, your repository does not.
- **CI is not tied to a vendor.** Add a workflow, start a runner anywhere it can run
  an OCI runtime (Docker, rootless Podman, or nerdctl), and Vole sends it work over
  SSH. Your build machines can be a server, a spare desktop, or a box in the closet.
- **It is easy to run.** One binary, one config file, and no extra services to
  operate. Vole can obtain its own TLS certificates, so a public instance does
  not need a proxy in front of it. You do not need a cloud account to get started.
- **Browser sign-in without passwords.** People who file issues can enroll a
  passkey from a one-time link; there is no password database to protect.
- **Admins can work from anywhere.** Instance admins can create accounts,
  repositories, and access rules over the same SSH connection, from any machine.
- **It is small on purpose.** Fewer moving parts, fewer things to break, and a
  codebase you can read. Vole focuses on the work most teams actually do.
- **It is open source.** The whole thing is yours to read, run, and change, under
  the [Apache License 2.0](LICENSE).

## What Vole is not

Vole is deliberately smaller than GitHub or GitLab. It does not try to be everything to
every team. If you need a large feature matrix or enterprise controls, another
forge is probably a better fit.

## Quick start

```sh
go build -tags libsqlite3,sqlite_fts5 -o vole ./cmd/vole

./vole admin init --dir .                       # create config and data/users.db
./vole admin account create you --key ~/.ssh/id_ed25519.pub
./vole admin repo create demo --owner you
./vole admin acl set-default-role demo read     # publish: the repository is private until you do this
./vole serve                                   # SSH :2222, web :8080
```

Vole links SQLite dynamically, so building needs a C compiler and the SQLite
development headers (`libsqlite3-dev` on Debian and Ubuntu, `sqlite-devel` on
Fedora and RHEL), and the binary needs `libsqlite3.so.0` where it runs.

Write with your key. Read without one:

```sh
git clone ssh://git@127.0.0.1:2222/demo.git     # read/write, key required
git clone http://127.0.0.1:8080/git/demo.git    # read only, no credentials
```

To let people file issues and approve change requests in a browser, set `public_url` to
the instance's `https://` address. Add `https_addr` if you want Vole to obtain the
certificate itself instead of running a proxy, then create an account and its
enrollment link:

```sh
vole admin account create reporter
```

To let people create their own accounts, set `open_registration = true` alongside
an HTTPS `public_url`. New accounts start with no repository-specific access; set
`open_registration_role = "contribute"` to give them an instance-wide role that
applies to every public repository.

New repositories are private. If someone opens a private repository on the web,
they get a `404` — the same answer as a repository that does not exist — so Vole
never confirms that it is there.

## Learn more

| If you want to… | Start here |
|---|---|
| Set up your first repository | [Getting started](docs/getting-started.md) |
| Put an instance on a server | [Deploying](docs/deploy/README.md) |
| Change bind addresses, limits, or proxy settings | [Configuration](docs/configuration.md) |
| Add accounts and choose what they can do | [Accounts and access](docs/accounts-and-access.md) |
| Keep issues with the code | [Issues](docs/issues.md) |
| Review and merge change requests | [Change requests](docs/change-requests.md) |
| Write CI workflows | [Workflows](docs/workflows.md) |
| Look up workflow and image fields | [Workflow reference](docs/reference/workflow-reference.md) · [Image reference](docs/reference/image-reference.md) |
| Run builds on your own machines | [Runners](docs/runner.md) |
| Store large files or lock editable files | [LFS](docs/lfs.md) |
| Publish a release | [Releases](docs/releases.md) |
| Host a website from a repository | [Sites](docs/sites.md) |
| Back up or recover an instance | [Operations](docs/operations.md) |
| Install a `.deb` or `.rpm` | [Packages](docs/packaging.md) |

Reference: [CLI commands](docs/cli.md) · [Architecture](docs/architecture.md)

Full index: [docs/README.md](docs/README.md).

## Development

```sh
go test -tags sqlite_fts5 ./...
vole workflow run verify  # everything CI runs, before you push
```

The checks live in [`.vole/workflows/verify.yaml`](.vole/workflows/verify.yaml),
so the workflow and `vole workflow run verify` cannot drift apart: a local run executes the
steps in the same image, so it needs a container runtime (Docker, Podman, or
nerdctl) rather than the tools installed on your `PATH`. The workflow needs network
for module downloads, which is why the runner that takes it is started with
`--container-network bridge`; the local run defaults to the same network.

Vole is also usable as a Go library. See
[Architecture § Using Vole as a library](docs/architecture.md#using-vole-as-a-library).

## Contributing and coding agents

This repository uses Vole for its own work. Start with
[CONTRIBUTING.md](CONTRIBUTING.md) for the forge workflow, issue and
change-request rules, and the checks to run before pushing. Coding agents should
also read [AGENTS.md](AGENTS.md), the short operational layer over the same
workflow.

## License

Apache License 2.0. See [LICENSE](LICENSE) for the terms and [NOTICE](NOTICE) for
bundled third-party components. Contributions are accepted under the same terms;
there is no contributor license agreement.
