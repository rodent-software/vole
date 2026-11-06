---
author: keenan
created: 2026-11-06T18:40:34Z
reply_to: ""
---
Removed the container deployment too. Head is `9bce372`; the change is docs plus deletions, nothing functional.

The argument that settled it: a Vole instance is one process whose state is a directory on local disk, so a container adds a layer without removing one — and it costs something real. The service unit's hardening disappears, and the CI half needs an OCI runtime the container only reaches through the host's socket, which is the thing `docs/runner.md` refuses. It was also the weakest path in practice: no image is published, so an upgrade meant a source checkout and a Go build where the package is one `apt install`, and CI never ran the container at all.

Gone: `deploy/docker/` (Dockerfile, compose, entrypoint, image config), `docs/deploy/docker.md`, `.dockerignore`, the Docker row in the index, `check_container()` and the `docker/entrypoint.sh` check in `check-deploy.py`.

Kept, deliberately: every other mention of Docker in the repository, because those mean the **CI container runtime** — `README.md`, `docs/workflows.md`, `docs/runner.md`, `.vole/images/*`, the `--container-runtime` flag. The only remaining `docker` string in the tree is Prism's `docker.js` grammar.

Where users who manage machines with Compose or Kubernetes now land: the index says there is no image and why, and tells them to give the forge a small VM of its own, where the first-boot file works unchanged. `deploy/README.md` keeps the same reasoning for contributors.

The deployment surface is now three files and a renderer:

```
deploy/cloud-init/vole.yaml      the forge
deploy/cloud-init/runner.yaml    a CI runner
deploy/cloud-init/render.sh      fills either one in
deploy/README.md
```

`vole workflow run verify` passes on the branch. `python3 scripts/check-deploy.py` no longer checks compose or Dockerfile paths; it checks the two templates, their boot scripts, and the runner's unit/env/template agreement.
