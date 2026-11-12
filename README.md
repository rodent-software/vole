# Vole

A free and open-source forge that lives in your Git repo.

Issues, change requests, reviews, and releases are files in a branch of the
repository they belong to, not rows in somebody else's database. Clone the repo
and you have all of it. The forge itself is one Go binary and one directory of
state.

## What you get

| Part | What it does |
|---|---|
| **Git hosting** | Clone over SSH and HTTP, browse code, store large files with LFS and locking |
| **Issues and review** | Issues, comments, change requests, and approvals, all in the repository |
| **CI** | Workflows and container jobs, run by a runner you host too |
| **Releases** | A tag with notes, with binaries and packages attached |
| **Sites** | A branch served as a static website |

## Quickstart

On Debian or Ubuntu:

```sh
sudo dpkg -i vole_0.2.0-1_amd64.deb
mkdir forge && cd forge
vole admin init --dir .
vole admin account create you --key ~/.ssh/id_ed25519.pub
vole admin repo create --owner you demo
vole serve
```

Then clone `ssh://git@127.0.0.1:2222/demo.git`, or open
<http://127.0.0.1:8080>. The walkthrough with every step explained is
[Quickstart](docs/quickstart.md); other ways to install are in
[Install](docs/install.md).

## Status

Vole is in an early preview. It is the primary forge for Rodent Software. Use it
at your own risk, and read [Architecture](docs/architecture.md) before you trust
it with anything you cannot lose.

## Documentation

[Documentation](docs/index.md) — guides, reference, and the trust model.

## Development

[DEVELOPMENT.md](DEVELOPMENT.md) builds and tests the source. Read
[CONTRIBUTING.md](CONTRIBUTING.md) before you contribute.

## License

Apache License 2.0 — see [LICENSE](LICENSE).
