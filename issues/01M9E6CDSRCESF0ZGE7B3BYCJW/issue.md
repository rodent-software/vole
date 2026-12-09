---
title: "Use Pacafile as the only in-repo image definition"
state: closed
author: keenan
created: 2026-12-09T20:02:12Z
labels:
  - ci
assignees:
  - keenan
---
A repository can define a job image two ways: the `.vole/images/*.yaml`
schema in `ci/image.go` (`version`/`from`/`env`/`run`) and a Pacafile
(`apiVersion`/`kind`/`spec`). The two describe the same object, and Vole
maintains its own parser, validator, field limits, docs, and build path for a
strict subset of what Paca already defines.

Make Pacafile the only in-repo image definition, and let Vole stop owning the
schema:

- `.vole/images/<name>.yaml` holds a Pacafile document. `image-file: <name>`
  still names it, and the file still lives directly under `.vole/images/`.
- Vole validates with `rodent.software/paca/pacafile` at push and queue time,
  then applies its own policy on top: file size cap, name matching the file,
  platform matching the job, a digest-pinned `paca://` base, a local `output.ref`,
  and refusal of the fields the runner does not honour (secrets, caches, copy,
  reboot, resources, timeouts).
- The pinned bytes, the digest, and the queue/run record do not change shape.
- The runner builds the pinned Pacafile with the same create/exec/commit path it
  uses today, driven by Paca's step list. Switching the executor to `paca build`
  is a follow-up gated on Paca resolving a remote base and leaving a materialized
  image.

Acceptance criteria:

- `ci/image.go` keeps only naming, pinning, and policy; the schema and its error
  messages come from `pacafile`.
- The imported Paca surface is `pacafile` and `artifact` only, and the build is
  still cgo-free for linux, darwin, and windows.
- Existing definitions are migrated, and a workflow that names an old-shape file
  fails with a message that points at Pacafile.
- The docs describe where a definition lives and what Vole adds, and link to
  Paca's Pacafile reference instead of restating the schema.
- `vole workflow check` and the verify workflow pass.
