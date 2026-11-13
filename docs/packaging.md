# Packages and upgrades

Vole releases include `.deb` and `.rpm` packages for `amd64` and `arm64`, plus
standalone Linux binaries, checksums, and an SBOM. This page describes the
installed package layout, upgrades, and Vole's own release build. For
installation, see [Install](install.md).

## What the package installs

| Path | Purpose |
|---|---|
| `/usr/bin/vole` | Vole binary with the release version embedded |
| `/usr/lib/systemd/system/vole.service` | Hardened forge service |
| `/usr/lib/systemd/system/vole-runner.service` | Runner service, disabled until configured |
| `/etc/vole/vole.toml` | Forge configuration, preserved as a conffile |
| `/etc/vole/runner.env` | Runner arguments, preserved as a conffile |
| `/etc/containers/registries.conf.d/50-vole-runner.conf` | Short-name registry resolution for rootless Podman |
| `/etc/containers/containers.conf.d/50-vole-runner.conf` | `cgroupfs` configuration for the system runner unit |
| `/usr/share/doc/vole/` | `LICENSE` and `NOTICE` |
| `/var/lib/vole/data` | Repositories, databases, objects, logs, secrets, and host key |

The packages depend on Git and system SQLite: `libsqlite3-0` on Debian and
Ubuntu, or `sqlite-libs` on Fedora, RHEL, and Rocky. The standalone binary has
the same runtime requirements; see
[Install a release binary](install.md#install-a-release-binary).

Installation creates the `vole` service account and initializes the data
directory. It does not create an instance admin or enable the forge service.
Follow [Deploy a server](deploy/index.md) to configure the origin, create the
first admin, and start Vole. Follow [Set up a runner](deploy/runner.md) to
configure the separate runner unit.

Run local administration as the service user so new files retain the correct
ownership:

```sh
sudo -u vole vole admin --config /etc/vole/vole.toml account list
```

## Service sandbox

The forge unit drops capabilities, sets `UMask=0027`, provides private temporary
and device trees, hides other processes, and makes `/var/lib/vole` its only
writable path. `MemoryDenyWriteExecute=true` is appropriate because the forge
runs no JIT.

To bind HTTP port 80 or HTTPS port 443, add only `CAP_NET_BIND_SERVICE`:

```ini
# /etc/systemd/system/vole.service.d/bind.conf
[Service]
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_BIND_SERVICE
```

Run `systemctl daemon-reload` and restart Vole after creating that drop-in. Do
not run the forge as root or relax its unit for CI; the runner has a separate
unit and security model.

## Upgrading

Database migrations run in place and cannot be rolled back by installing an
older binary. Back up and test recovery before upgrading:

1. Follow [Back up an instance](operations.md#back-up-an-instance), including
   `users.db`, `runs.db`, secrets, repositories, objects, logs, and host keys.
2. Install the new package with `dpkg -i`, `apt install ./<package>`, or
   `dnf install ./<package>`.
3. Restart the service if the package manager did not do so:

   ```sh
   sudo systemctl restart vole
   ```

4. Check `vole version`, the service log, account sign-in, an SSH clone, and CI
   runner connectivity.

Upgrade the instance before its runners. See
[Set up a runner § Upgrade](deploy/runner.md#upgrade).

## How Vole's release is built

`.vole/workflows/release.yaml` runs on annotated `v*` tags. It tests and scans
the tagged source, cross-compiles Linux binaries for both architectures, builds
packages with [nfpm](https://nfpm.goreleaser.com), generates an SBOM, writes
`SHA256SUMS`, and attaches the results to the tag's release.

The job requires bridge networking to download Go modules and pinned build
tools. Cross-compilation means any trusted Linux runner with the required image
can produce both architectures.

Reproduce the commands from a tagged checkout:

```sh
git switch --detach v0.2.0
go run ./cmd/vole workflow run release
```

A local workflow run checks the build in the defined container but does not
publish artifacts. The version comes from
`git describe --tags --exact-match`; an untagged checkout stops before building.
Build outputs use the tag commit time to support byte-for-byte reproduction.

## Release contents and SBOM

A Vole release includes:

- `vole-linux-amd64` and `vole-linux-arm64`;
- Debian and RPM packages for both architectures;
- `vole-<version>.sbom.cdx.json` in CycloneDX JSON;
- `SHA256SUMS` covering every attached artifact.

The SBOM lists linked Go modules, their versions and `go.sum` hashes, the Go
toolchain, and detected license evidence. One SBOM covers both architectures
because they share a module graph. It names the `go-sqlite3` binding but cannot
identify the system `libsqlite3` version installed beside the binary; query the
operating system package for that component.

To regenerate the SBOM from a tag:

```sh
go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.9.0 \
  app -json -noserial -std -licenses -main cmd/vole -output SBOM.cdx.json .
```

The release workflow replaces the tool's wall-clock timestamp with the tag
commit time so rebuilding one tag produces the same SBOM.

## Package verification in CI

`.vole/workflows/verify.yaml` builds and packages one architecture on every
branch push using the same `packaging/nfpm.yaml`. Definition, path, and unit
errors therefore fail before a release tag. `scripts/check-deploy.py` also
renders and validates the cloud-init deployment files.

## Next

- [Releases](releases.md) — create and attach project releases.
- [Operations](operations.md) — back up and restore the installed state.
- [Deploy a server](deploy/index.md) — configure the packaged forge.
