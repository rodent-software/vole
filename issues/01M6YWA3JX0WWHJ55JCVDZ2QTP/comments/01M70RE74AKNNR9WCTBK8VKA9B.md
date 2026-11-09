---
author: keenan
created: 2026-11-09T18:16:59Z
reply_to: ""
---
Taking this with #237 and #241 as one change.

Choosing the second option: the runner's side, not qualifying references in
`.vole/images/*.yaml`. The repository's own images are not the population that
matters — a contributor adds a workflow with a digest-pinned short name and the
build fails on Debian and Ubuntu until an operator edits a file the contributor
cannot see. A drop-in covers those too.

- The package ships `/etc/containers/registries.conf.d/50-vole-runner.conf` with
  `unqualified-search-registries = ["docker.io"]`, as a conffile.
- Numbered at `50` so a site that wants a different list writes `99-site.conf`,
  which is read after it.
- Every install path (package, manual steps, cloud-init) already installs the
  package, so `deploy/cloud-init/runner.yaml` needs no change and no second copy
  of the setting can drift.
- `docs/deploy/runner.md` and `docs/packaging.md` say the file exists, that the
  digest is the pin and the list only says where to look, and what the failure
  looks like without it, because that error currently reads like a workflow bug.
- Keeping podman's search-list semantics rather than rewriting names in code, so
  the resolution stays something an operator can inspect and change.
