# Game development

Game projects combine small text files that merge cleanly with large binaries
that do not. Vole gives that split first-class support: standard Git LFS and
server-enforced file locks, browser previews for images and 3D models, Paca VM
images for engine toolchains, GPU-labelled runners, and releases with channels
for nightly and stable builds.

This guide covers the repository setup and build pipeline for Godot, Unity, and
Unreal projects. Engine paths and export presets differ; treat the commands as
the shape to adapt rather than a fixed template.

## 1. Decide what belongs in LFS

Keep source, scenes, project settings, and small metadata in Git so they remain
reviewable and mergeable. Track binary art, audio, video, models, and engine
asset files in LFS.

| Engine | Track in LFS | Keep in Git |
|---|---|---|
| Godot | Textures, audio, video, `.blend`, `.glb`, large `.obj` | `.gd`, `.tscn`, `.tres`, `.import`, `project.godot`, small SVGs |
| Unity | `.psd`, textures, audio, `.fbx`, `.unity`, `.prefab`, `.asset`, `.mat`, `.anim` | `.cs`, `.shader`, `.meta`, `Packages/`, `ProjectSettings/` |
| Unreal | `.uasset`, `.umap`, `.ubulk`, `.uexp`, `.upk` | `.uproject`, `.uplugin`, `Config/*.ini`, C++ source, rendering programs |

Always keep Unity `.meta` and Godot `.import` files in Git: they contain stable
GUIDs and import settings that the engine needs even when the paired asset is an
LFS pointer. Do not put `project.godot`, `Packages/`, `ProjectSettings/`, or
`Config/` in LFS just because a lock file is large.

Install Git LFS on each workstation and let `git lfs track` write
`.gitattributes`:

```sh
git lfs install
git lfs track "*.png" "*.wav" "*.ogg" "*.glb" "*.blend"
git add .gitattributes
git commit -m "Track game assets with LFS"
```

The generated lines use the standard filter, and `-text` prevents Git from
normalising binary content:

```gitattributes
*.png filter=lfs diff=lfs merge=lfs -text
*.ogg filter=lfs diff=lfs merge=lfs -text
*.glb filter=lfs diff=lfs merge=lfs -text
*.blend filter=lfs diff=lfs merge=lfs -text
```

Useful engine-specific patterns:

```gitattributes
# Godot
*.png filter=lfs diff=lfs merge=lfs -text
*.jpg filter=lfs diff=lfs merge=lfs -text
*.ogg filter=lfs diff=lfs merge=lfs -text
*.wav filter=lfs diff=lfs merge=lfs -text
*.glb filter=lfs diff=lfs merge=lfs -text
*.blend filter=lfs diff=lfs merge=lfs -text
```

```gitattributes
# Unity
*.psd filter=lfs diff=lfs merge=lfs -text
*.png filter=lfs diff=lfs merge=lfs -text
*.wav filter=lfs diff=lfs merge=lfs -text
*.mp3 filter=lfs diff=lfs merge=lfs -text
*.fbx filter=lfs diff=lfs merge=lfs -text
*.unity filter=lfs diff=lfs merge=lfs -text
*.prefab filter=lfs diff=lfs merge=lfs -text
```

```gitattributes
# Unreal
*.uasset filter=lfs diff=lfs merge=lfs -text
*.umap filter=lfs diff=lfs merge=lfs -text
*.ubulk filter=lfs diff=lfs merge=lfs -text
*.uexp filter=lfs diff=lfs merge=lfs -text
```

A large raw binary committed outside LFS still pushes, but Vole warns on the
push with the path and the `git lfs track` pattern to use. Treat that warning as
a mistake to fix in the next commit or in a migration; a file that is already
committed as a raw blob is not converted by adding a pattern afterwards.

## 2. Set storage limits for a game repository

Defaults target ordinary software projects. Game builds and source assets need
larger bounds. Set them on the instance in `vole.toml` and restart Vole:

```toml
# Raw Git blobs. LFS pointers are small, so this does not cap LFS assets.
max_blob_bytes = 104857600

# One whole push. A large initial LFS pointer push is still small; the LFS
# transfer itself has its own object bound.
receive_max_bytes = 1073741824

# One LFS object, and the repository's total LFS plus artifacts and logs.
lfs_object_max_bytes = 10737418240
repo_max_lfs_bytes = 107374182400

# Warn when a raw binary larger than this is committed outside LFS.
lfs_warn_bytes = 5242880
```

`lfs_object_max_bytes` defaults to 2 GiB and `repo_max_lfs_bytes` defaults to
`0` (no limit). Size both for the largest asset or packaged build you expect to
publish and for the number of revisions you will keep. LFS uploads, CI logs, and
run artifacts share `repo_max_lfs_bytes`; a push or upload above it is refused at
the boundary rather than after the disk fills.

Garbage collection is manual on the instance host. Preview it before removing
anything, then choose a grace period longer than your slowest upload:

```sh
vole admin gc --dry-run
vole admin gc --grace 24h
```

See [LFS and file locking](../lfs.md) and
[Configuration](../configuration.md#set-resource-limits) for the full settings
and storage rules.

## 3. Lock assets that cannot be merged

Locks prevent two people from overwriting the same scene, level, mesh, or other
binary. The Git LFS client talks to Vole's locking API over SSH, so clone the
repository with its SSH URL even if you read it over HTTPS:

```sh
git clone ssh://git@forge.example.com:2222/game.git
cd game
git lfs install
git lfs lock Content/Characters/Hero.uasset
git lfs locks
```

The repository's **Locks** page at `https://forge.example.com/game/locks` lists
every current lock, its owner, and when it was taken. While a lock exists, Vole
refuses any push that changes that path, even from a client with its local hook
disabled. Commit and push the work, then release the lock:

```sh
git lfs unlock Content/Characters/Hero.uasset
```

A repository admin can release another account's lock after its owner leaves:

```sh
git lfs unlock --force Content/Characters/Hero.uasset
```

The override requires an admin key and is recorded in `data/audit.log`. Paths
with spaces and non-ASCII characters are supported. Locks are server state in
`data/instance.db`, not Git refs, so include them in instance backups. An HTTPS
clone can read and fetch objects but cannot take or list locks.

## 4. Migrate an existing project to LFS

Adopting Vole for a project whose history already contains raw assets is a
history rewrite. Plan it before opening the repository to collaborators. Install
Git LFS, migrate the patterns, inspect the result, and push the rewritten
history:

```sh
git lfs install
git lfs migrate info --everything
git lfs migrate import --include="*.uasset,*.umap,*.ubulk,*.uexp" --everything
git lfs ls-files | head
git push --force-with-lease origin main
```

`migrate import` rewrites commits and uploads the objects as pointers. A
contributor cannot force-push a shared branch; coordinate the rewrite with a
maintainer and with everyone who has a clone. Verify a fresh clone downloads the
assets before asking the team to switch:

```sh
git clone https://forge.example.com/game.git /tmp/game-check
cd /tmp/game-check
git lfs pull
```

Vole's release source archives resolve LFS pointers to the stored bytes, and the
raw and blob web views serve the LFS content too, so a repository can move to LFS
without breaking links or downloads.

## 5. Build engines in CI

CI jobs run in Paca VMs on a runner host. A job declares its guest:
`linux-amd64` and `linux-arm64` run on Linux hosts, `macos-arm64` runs on Apple
silicon, and `windows-amd64` runs on a Windows host with Hyper-V and a prepared
Windows VHDX image. Windows jobs run steps in PowerShell and use
`C:\workspace`, `C:\cache`, and `C:\run\vole` as their guest paths. Build
Windows targets on a Linux or macOS toolchain if your engine supports
cross-compilation, or run a Windows runner when the build needs Windows itself.

Use `runs-on` for real machine capabilities such as a GPU. Start a runner with
the matching labels and enough memory for the editor:

```sh
vole runner --remote ssh://git@forge.example.com:2222 \
  --label game --label gpu \
  --network bridge --memory 16G --cpus 8 --jobs 2 \
  --known-hosts ~/.ssh/known_hosts --guest linux/amd64
```

Learn the runner setup in [Runners](../runner.md), and label jobs with
`runs-on: [game, gpu]` when they need that machine.

### Materialize LFS assets in the job

A runner checks out the Git tree with LFS pointer files. To build from the real
assets, give the job a read-capable bot identity with `acts-as:` and run
`git lfs pull` in the VM. Create the bot and grant it the `runner` role on the
repository (a `reader` role is enough for downloads; `runner` also lets the job
upload LFS objects if it needs to):

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  account create game-ci --bot --key game-ci.pub --role runner
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-role game game-ci runner
```

Include `git-lfs` and `openssh-client` in the job image, declare `acts-as:
game-ci` and `network: bridge` on the job, and add a first step:

```yaml
    acts-as: game-ci
    network: bridge
    steps:
      - name: materialize LFS assets
        run: |
          set -eu
          git lfs install --local
          git lfs pull
```

The per-run credential lets `git lfs pull` read the repository's LFS objects
over SSH without storing a key in a repository secret. It expires when the run
ends.

### Godot

Godot can export from Linux without a display. Define a reusable Pacafile that installs
the engine and its export templates. The base image is the pinned Debian image
from [Images](../images.md#base-images):

```yaml
# .vole/images/godot.yaml
version: v1alpha2
name: godot
platform:
  os: linux
  arch: amd64
from: paca://rodent.software/paca/images/debian:bookworm-amd64@sha256:5e6535980b526b89e58e1bcb82207cface551d5b324904989303e8ecffdadf0c
build:
  shell: /bin/sh -c
  env:
    DEBIAN_FRONTEND: noninteractive
  steps:
    - run: apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git git-lfs openssh-client unzip libgl1 libx11-6 libxcursor1 libxinerama1 libxrandr2 libxi6 libasound2 && rm -rf /var/lib/apt/lists/*
    - run: |
        set -eu
        # Pin the release and verify its checksum in a real project.
        version=4.4.1-stable
        template_version=4.4.1.stable
        base="https://github.com/godotengine/godot/releases/download/${version}"
        curl -fsSL -o /tmp/godot.zip "${base}/Godot_v${version}_linux.x86_64.zip"
        unzip -q /tmp/godot.zip -d /opt/godot
        ln -sf "/opt/godot/Godot_v${version}_linux.x86_64" /usr/local/bin/godot
        curl -fsSL -o /tmp/templates.tpz "${base}/Godot_v${version}_export_templates.tpz"
        mkdir -p /opt/godot/templates
        unzip -q /tmp/templates.tpz -d /opt/godot/templates
        mkdir -p "/opt/godot/data/godot/export_templates/${template_version}"
        cp -a /opt/godot/templates/templates/. "/opt/godot/data/godot/export_templates/${template_version}/"
        rm -rf /tmp/godot.zip /tmp/templates.tpz /opt/godot/templates
image:
  env:
    XDG_DATA_HOME: /opt/godot/data
    XDG_CACHE_HOME: /cache/godot
```

Adjust the Godot version, binary name, and export template directory to the
release you pin. The image build has network access for its package manager but
no repository build context or build secrets; install the engine in the build
steps or import a prepared Paca image that already carries it. Replace
`"Linux/X86_64"` with the export preset name in your `export_presets.cfg`.

```yaml
# .vole/workflows/build.yaml
version: 1
name: Game build
description: Export the Godot project for Linux on every push to main.
on:
  push:
    branches: [main]
jobs:
  export-linux:
    name: Export Linux
    guest: linux-amd64
    image-file: godot
    runs-on: game
    network: bridge
    acts-as: game-ci
    env:
      XDG_CACHE_HOME: /cache/godot
    steps:
      - name: materialize LFS assets
        run: |
          set -eu
          git lfs install --local
          git lfs pull
      - name: import assets
        run: godot --headless --path . --import
      - name: export
        run: |
          set -eu
          mkdir -p dist/linux
          godot --headless --path . --export-release "Linux/X86_64" dist/linux/game.x86_64
    artifacts:
      - path: dist/linux/*
```

Use a separate tag-triggered workflow with `release: true` to attach the export
to a release; a job with `release: true` must run for an annotated tag.

### Unity

Unity needs its licensed editor and the build-support modules in the job image.
Because image builds have no secrets, bake the editor into a Paca image or
install it in a Pacafile from a source you are entitled to redistribute within
your team, then activate the license at job runtime from repository secrets:

```sh
vole secret set game UNITY_LICENSE --from-file Unity_lic.ulf
printf '%s' 'build@example.com' | vole secret set game UNITY_EMAIL
vole secret set game UNITY_PASSWORD
```

Store the license value from a file or standard input; never commit it to the
repository or print it in a step. A typical job declares the secrets and runs
the editor in batch mode:

```yaml
jobs:
  build-linux:
    guest: linux-amd64
    image-file: unity
    runs-on: game
    network: bridge
    acts-as: game-ci
    secrets: [UNITY_LICENSE, UNITY_EMAIL, UNITY_PASSWORD]
    timeout: 3h
    steps:
      - name: materialize LFS assets
        run: |
          set -eu
          git lfs install --local
          git lfs pull
      - name: activate and build
        run: |
          set -eu
          : "${UNITY_LICENSE:?UNITY_LICENSE is not set}"
          mkdir -p dist/linux
          # Use the editor path installed in your image.
          unity-editor -batchmode -nographics -quit \
            -projectPath . \
            -buildTarget Linux64 \
            -executeMethod BuildScript.BuildLinux \
            -logFile dist/unity.log
```

Use a macOS runner (`guest: macos-arm64`) with an image that has Xcode and the
Unity macOS/iOS modules for Apple targets, or a Windows runner
(`guest: windows-amd64`) with a prepared Windows image for Windows targets.
Secrets are mounted read-only at `/run/vole/secrets.env` on POSIX guests or
`C:\run\vole\secrets.env` on Windows guests, and are available to every
process in the job; masking in logs is best effort, and a secret written into an
artifact or site is published. Keep the license out of published files.

### Unreal

Unreal builds are large and take time. Build or import a Paca image that carries
the pinned Unreal Engine installation, or install it during the image build from
your licensed source. Then run the Unreal build automation in a long-timeout job:

```yaml
jobs:
  build-linux:
    guest: linux-amd64
    image-file: unreal
    runs-on: game
    network: bridge
    acts-as: game-ci
    timeout: 4h
    steps:
      - name: materialize LFS assets
        run: |
          set -eu
          git lfs install --local
          git lfs pull
      - name: build and cook
        run: |
          set -eu
          mkdir -p dist/linux
          /opt/UnrealEngine/Engine/Build/BatchFiles/RunUAT.sh BuildCookRun \
            -project="$PWD/MyGame.uproject" \
            -noP4 -platform=Linux -clientconfig=Shipping \
            -cook -allmaps -build -stage -pak \
            -archive -archivedirectory="$PWD/dist/linux"
    artifacts:
      - path: dist/linux
```

For macOS or iOS targets, use a `macos-arm64` job on a macOS runner with an
image that carries the matching engine and Xcode. For Windows targets, use a
`windows-amd64` job on a Windows Hyper-V runner with a prepared Windows image
that carries Unreal Engine, and run the Windows automation (for example
`RunUAT.bat BuildCookRun`) in its PowerShell step.

### Job limits to plan for

- A job's wall-clock budget is at most 4 hours; use `timeout:` so a hung import
  or cook stops with a useful run record.
- One run publishes at most 32 artifact declarations, 256 files, and 4 GiB in
  total. Split large per-platform builds into separate jobs or workflows, and
  keep packed downloads under the run artifact bound.
- The runner mounts a reusable cache at `/cache` (`C:\cache` on Windows); point
  engine, package manager, and rendering caches there in `image.env` or the
  job's `env:`.
- A missing declared secret leaves its variable unset and logs a note. Add
  `: "${NAME:?NAME is not set}"` when a build needs the value.

## 6. Preview assets while reviewing

Vole previews images and 3D models in the code browser, on commit and compare
diffs, in a change request's Files tab, and in Markdown such as a README or issue
body. No configuration is needed.

| Kind | Extensions |
|---|---|
| Images | `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.bmp`, `.ico`, `.svg` |
| 3D models | `.stl`, `.obj`, `.gltf`, `.glb`, `.3mf` |

Models turn and zoom in the browser, and a diff can link both sides so the same
angle compares before and after. Images over 32 MiB and models over 64 MiB in the
code browser fall back to a download link; a Markdown path is offered to the
viewer regardless of size. Compressed glTF that needs Draco, KTX2, or meshopt is
not supported, and `.mtl` companion files are not loaded for OBJ.

LFS-backed assets are served through the same views, so a texture or `.glb`
tracked in LFS previews without checking it out. `.fbx` is not previewed; export
a reviewable `.glb` or `.gltf` when you want visual review. Godot scripts,
rendering programs, and scenes get syntax highlighting and file icons, and the
repository overview recognises Godot scripts, rendering programs, and Godot
project files.

## 7. Publish builds and channels

Create an annotated tag with release notes and push it:

```sh
vole release create v0.1.0 -F notes.md
git push --follow-tags
```

A tag workflow can build each platform and attach the files directly:

```yaml
# .vole/workflows/release.yaml
version: 1
name: Release
description: Build platform exports for an annotated version tag.
on:
  push:
    tags: ["v*"]
jobs:
  linux:
    guest: linux-amd64
    image-file: godot
    runs-on: game
    network: bridge
    acts-as: game-ci
    steps:
      - name: materialize LFS assets
        run: |
          set -eu
          git lfs install --local
          git lfs pull
      - name: export
        run: |
          set -eu
          mkdir -p dist/linux
          godot --headless --path . --export-release "Linux/X86_64" dist/linux/game.x86_64
    artifacts:
      - path: dist/linux/*
        release: true
```

Attach files manually when your build runs elsewhere:

```sh
vole release attach v0.1.0 dist/linux dist/windows
vole release channel set stable v0.1.0 -m "First playable release"
vole release channel set beta v0.2.0-rc1 -m "Beta build"
```

A channel is a stable URL that points at one annotated release. Moving it keeps
download URLs constant:

```text
https://forge.example.com/game/channels/stable/game-linux.x86_64
```

The release named by a channel is frozen until the channel moves. Downloads
support conditional requests and byte ranges, and source archives include the
stored LFS contents. See [Releases](../releases.md) for the file and channel
rules.

## Next

- [LFS and file locking](../lfs.md) — storage, locks, limits, and garbage
  collection.
- [Workflows](../workflows.md) and [Runners](../runner.md) — images, labels,
  caches, secrets, artifacts, and job limits.
- [Customization](../customization.md#media-previews) — image and model preview
  behavior.
- [Releases](../releases.md) — release files, channels, and downloads.
