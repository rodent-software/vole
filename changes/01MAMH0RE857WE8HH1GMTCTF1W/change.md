---
title: "Remove image storage and build PacaFiles on each runner"
state: open
author: keenan
base: main
head: 9f087260c212c936d838d6b74909025a4f51414b
head_ref: feat/remove-image-storage
created: 2026-12-24T17:19:12Z
---
## Summary

Removes Vole's image storage completely and makes every CI job build a self-contained PacaFile on the runner host.

- **Removed server image storage**: deleted `core/images` and the repository `paca` branch special-casing across hooks, ref scoping, CI queue/reconcile/candidates, repository validation, branch pickers, and the web Images page/template/route/nav. LFS remains for ordinary repository large files and releases.
- **Workflow policy**: jobs now require `image-file:` naming a PacaFile under `.vole/images/`. `image:` is rejected with a migration error. Every definition must use `from: scratch` with a platform `bootstrap`; remote/local prebuilt bases are refused.
- **Runner execution**: the Paca executor no longer pulls remote references or manually creates/execs/commits derived images. It runs `paca build -f <pinned definition> -t vole-image-<digest>` and reuses the local image by definition digest. Local `--image-max-age` pruning still calls `paca image prune`.
- **Repository recipes**: `.vole/images/verify.yaml` and `release.yaml` are self-contained from the catalog Ubuntu rootfs and install Go/packages on the host. Removed stale `PACA_REMOTE` runner configuration and updated docs, CLI help/reference, and tests.

## Verification

- `go test ./...`, `go vet ./...`, `GOOS=windows GOARCH=amd64 go vet ./...`, `GOOS=darwin GOARCH=arm64 go vet ./...`.
- `scripts/check-links.py`, `mkdocs build --strict`, `scripts/check-install.sh`, `scripts/check-runner-install.sh`, `scripts/check-deploy.py`, and generated `docs/cli.md` check.
- End-to-end with the new Paca binary: `vole workflow run` built a scratch PacaFile on the host, ran a job in it, and read back `image.env`.
