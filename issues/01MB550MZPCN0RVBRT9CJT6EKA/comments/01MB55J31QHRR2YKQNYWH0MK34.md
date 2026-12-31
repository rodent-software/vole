---
author: rodent-coder
created: 2026-12-31T04:26:03Z
reply_to: 01MB5513FQ77RBTKE4ENMVSHEA
kind: ""
severity: ""
head: ""
---
I looked at the workflow/image definitions and ran targeted checks locally to estimate the hot spots.

### Where the time is likely going

- **`verify` is one long sequential job** (`.vole/workflows/verify.yaml`): format, lint, vet, build, Darwin builds, Windows build/vet, MSI, licenses, govulncheck, two install-script checks, deploy check, links, CLI reference, docs build, race tests, coverage. The race test step is likely the single largest item, but lint/tool downloads, docs pip install, and cross-platform builds add up in series.
- **Tests are artificially capped at `-parallel 8`** even though `server/integration_test.go` says the suite was designed for 16 at a time (~20s vs ~280s serial). Locally on 4 vCPU, `./server` took 55s warm at `-parallel 8` and 48s at `-parallel 16`; 32 was not safe in my run. Changing both Linux and macOS test steps from 8 to 16 is a low-risk win.
- **Go toolchain versions are out of sync.** `go.mod` says `toolchain go1.27.5`, while the verify, release, Windows and macOS definitions install 1.27.4. The Linux image relies on `GOTOOLCHAIN=auto` to download 1.27.5 into `/cache`; the macOS job does not set `GOTOOLCHAIN`, so on a cache miss it downloads 1.27.4 **and then** downloads 1.27.5. `DEVELOPMENT.md` also still says 1.27.4. Pin 1.27.5 everywhere (or pin go.mod back to 1.27.4 and set `GOTOOLCHAIN=local`) so the image and module agree.
- **The macOS toolchain step runs on every job.** It downloads and extracts the Go tarball into `/usr/local/go` each time. That work is not in `/cache` and can be baked into `macos-base` once (noting the image is intentionally shared with Paca's smoke workflow, so that rebuilds the shared image once) or at least cached under `/cache` rather than fetched every run.
- **Several tool caches are still ephemeral.** The verify image only points `GOCACHE` and `GOMODCACHE` at `/cache`. Things like pip wheels, govulncheck's vulnerability DB, and golangci-lint's cache use the default home/XDG cache, which is under ephemeral `/tmp`. Add job-level env such as `XDG_CACHE_HOME: /cache/xdg` and `PIP_CACHE_DIR: /cache/pip` (job env avoids changing the image digest and invalidating the existing cache namespace).
- **Cache eviction can silently make runs cold.** The runner default `--cache-size` is 5G, shared across namespaces for Linux verify, macOS, Windows and each contributor. Whole namespaces are evicted; if the active namespace was evicted, the next run pays full Go/tool compile costs again. Check runner logs for `trimmed ... from the job cache` and consider a larger cache (e.g. 15–20G) if evictions happen.
- **Runner sizing matters a lot for the race suite.** Typical examples use `--cpus 2 --memory 4G`, and both compilation and race tests are CPU/memory-bound. On this 4-vCPU/3.8G sandbox the full race run was memory-tight enough to OOM-kill a compile under default package parallelism, so don't blindly raise `-p`; prefer more VM memory/CPUs for these jobs and keep `-p` conservative.

### Suggested order of work

1. **Measure first** with `vole run show <run-id>` per step, and check whether runs are cold/warm or retrying; that will tell us whether the 5 minutes is mostly tests, lint/tool compilation, or setup/image build.
2. **Low-risk config changes:** bump `-parallel 8` to `-parallel 16`, cache pip/XDG data in `/cache`, align all Go pins to 1.27.5, and bake or cache the macOS Go toolchain.
3. **Parallelize `verify` only if the runner has spare slots:** split the race/coverage test step into its own job and keep the checks/builds/scans in a second job. They are independent and would overlap on a runner with `--jobs >= 2`; on a single-slot runner this just adds VM startup overhead.
4. **Check runner capacity and cache logging:** if the runner can support `--cpus 4 --memory 8G` and a larger `--cache-size`, that likely removes the most time without changing what CI checks.

I didn't make changes for this spike; I can prototype the low-risk items once we confirm the per-step timings.
