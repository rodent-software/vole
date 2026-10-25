# Workflows

A workflow describes what CI runs: which branches and tags trigger it, which
steps each job executes, and what it publishes. Machines and execution belong to
[runners](runner.md); this page is about the project side.

For every field, limit, and default, see the [Workflow reference](reference/workflow-reference.md).

## Add a workflow

Workflows live in `.vole/workflows/*.yaml`. When you push a new workflow, Vole
checks it before accepting the push, so a broken workflow is rejected early.

```yaml
version: 1
on:
  push:
    branches: [main]
jobs:
  build:
    runs-on: [linux, arm64]  # only a runner with both labels takes this job
    image: golang:1.27-bookworm
    steps:
      - name: test
        run: go test ./...
      - name: build
        run: make dist
    artifacts:
      - path: dist/*
    pages:
      path: site/            # publish this directory as the repository's site
```

Every job must name the environment it runs in, with exactly one of `image:` or
`image-file:`. A workflow that names neither fails the push that introduced it.
See [Images](#images) for the two forms.

Triggers work like this:

- `on.push.branches` limits a workflow to certain branches.
- `on.push.tags` limits it to tag pushes.
- A workflow with neither runs on every branch.
- A workflow that names `tags:` runs only on tags.

`runs-on` asks for a runner with every label in the list. A job with no `runs-on`
can run anywhere. See [Runners § Start a runner](runner.md#start-a-runner) for what the
labels mean on the machine.

When a push starts a job, Vole remembers the exact commit, the exact workflow
file, and the exact image definition. Editing any of them later does not change a
job that is already queued.

## Images

A job can name a registry image directly:

```yaml
jobs:
  build:
    image: golang:1.27-bookworm@sha256:...
```

Or keep a reusable definition under `.vole/images/` and reference it by name:

```yaml
# .vole/images/go.yaml
version: 1
from: golang:1.27-bookworm
env:
  CGO_ENABLED: "0"
run:
  - apt-get update && apt-get install -y --no-install-recommends jq
```

```yaml
jobs:
  build:
    image-file: go
    steps:
      - run: go test ./...
```

`image-file: go` resolves `.vole/images/go.yaml`. For the complete definition
schema, see the [Image reference](reference/image-reference.md). A definition has:

| Field | Meaning |
|---|---|
| `version` | Required; currently `1` |
| `from` | Required base image reference |
| `env` | Optional environment variables for the image |
| `run` | Optional build commands; each becomes a `RUN` |

Definitions are validated when the workflow is pushed, including definitions
that are not referenced, and they are pinned with the run. The runner builds the
image locally and tags it by the definition digest, so later jobs with the same
definition reuse the build. See [Runners § Images](runner.md#images-and-image-builds)
for the execution, caching, and security details.

An image definition is code: its build runs on the runner through the OCI
builder, so approving a contributor tip that changes a definition also approves
that build. Prefer rootless Podman and pin the base image by digest.

The image is the dependency manifest. It should contain the toolchains and system
packages the builds need, plus `/bin/sh` and a POSIX `sleep` (Vole runs shell steps
and keeps the container alive between them). Pin the base image by digest; a
mutable tag changes what a build means.

## Contributor branches

A push to `refs/heads/contrib/<name>/...` queues no work by itself. Those
branches contain code from outside the project's maintainer group, and running a
workflow executes it on a runner. CI is held until a maintainer or admin opens the
repository page and chooses **Allow CI for this tip** next to the contributor
branch.

The approval is keyed by the exact commit, not by the branch. A new commit or a
force-push is a new decision, so the contributor cannot push once and inherit
approval forever. The approval is stored in the CI queue database, so a
reconciliation or a temporary queue outage does not silently run an unapproved
tip.

Allowing CI queues every workflow that applies to the branch. Workflows with no
`on.push.branches` filter run on every branch, including names with slashes such
as contributor branches.

## Check and run a workflow locally

You can check workflows before pushing:

```sh
vole workflow check
vole workflow list
```

You can also run the steps without a server or a runner. From the repository root:

```sh
vole workflow run                 # every job in every workflow
vole workflow run build           # every job in build.yaml
vole workflow run ci -j test      # one job in one workflow
vole workflow run -j test         # the job named test in every workflow
```

A workflow can be named with or without its extension (`ci` or `ci.yaml`). Steps
run in the working tree, in the order the workflow declares them. The command
stops at the first failure and exits with that step's status, so it can wrap a
script. It validates the workflow first, with the same checker a push uses.

A local run is a check of the commands, not a rehearsal of the push. It ignores
`on.push` filters, `runs-on`, and the job image, and it does not publish artifacts
or deploy a site. It sets `CI=true`, `VOLE_CI=1`, and `VOLE_CI_LOCAL=1`, gives
each step its declared timeout, and reads no standard input. Jobs share your
working tree, so a later job sees files an earlier one wrote; a pushed run starts
each job from a clean checkout in its image.

## Artifacts

Use `artifacts:` to list files that a build should publish. Vole expands the
patterns in the checkout after the steps pass, then uploads the files to the same
storage used by LFS and CI logs.

```yaml
artifacts:
  - path: dist/*
```

Artifacts appear on the run page with a download link:

```sh
curl -OJ http://host/r/demo/runs/01M5.../artifacts/tool-linux
sha256sum tool-linux
```

A pattern that matches nothing fails the job. A build that stopped producing the
declared file is exactly what the declaration is meant to catch. If two matches
have the same base name, Vole refuses them so nothing is published under an
unexpected name.

A run artifact belongs to its run. It is not a release artifact. Moving one into a
release is a separate step (`vole release attach`). Run artifacts are kept for as
long as the run exists.

## Build a release

A tag push can build a release. Mark the artifacts `release: true`:

```yaml
version: 1
on:
  push:
    tags: ['v*']
jobs:
  release:
    image: golang:1.27-bookworm
    steps:
      - name: build
        run: make dist
    artifacts:
      - path: dist/*
        release: true
```

```sh
git tag -a v1.0.0 -m "first release"     # needs notes and a tagger
git push origin refs/tags/v1.0.0         # the runner builds and publishes
```

The record on the `vole` branch names the build (`release: v1.0.0 artifacts from
run 01M5...`), so `git log vole` shows which run shipped the files. A lightweight
tag is refused: it has no release notes and no tagger. A tag run never counts as a
branch's required check, even if the tag points at that branch's tip.

See [Releases](releases.md) for the release page and artifact rules.

## Publish a website

`pages:` publishes a directory as the repository's website, using the same rules
as `vole pages deploy`: the branch contains exactly those files, so a page removed
from the build stops being served.

```yaml
pages:
  path: site/
```

The commit names the build (`site: main from run 01M5... (6beaa53)`), so
`git log pages` shows what put that tree there.

Vole refuses the deploy if the run is no longer the newest commit on its branch.
An older build finishing late must not silently roll the site back. The run log
explains why:

```text
this run built f1f415ec but main is at 6beaa530 now; the site was not deployed
```

Only one job per workflow can publish the site. The branch name is set by the
instance (`pages_ref`), not by the workflow.

## What happens to a queued workflow

Pushing again cancels queued runs for the commit it replaced. It never cancels a
run that is already in progress. Finished runs become records on the repository's
`vole` branch.

For what happens when a runner disappears, how work is requeued, and how finished
history is rebuilt, see [Runners § Scheduling and the queue](runner.md#scheduling-and-the-queue).
