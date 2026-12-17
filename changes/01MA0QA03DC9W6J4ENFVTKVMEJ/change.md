---
title: "Add a Windows service mode for the CI runner"
state: merged
author: keenan
base: main
head: e3d0b72ad9cf1deacb39c7c4aca7990a1022a1b6
head_ref: feat/windows-runner-service
created: 2026-12-17T00:44:18Z
merged_base: 7f4c5fc55a2b83bee80cf4f8c9cec2b9f2ddead7
merged_head: e3d0b72ad9cf1deacb39c7c4aca7990a1022a1b6
merged_by: keenan
merged_at: 2026-12-17T00:58:10Z
---
Adds a real Windows service mode for the CI runner, following the design already
used by `vole serve` so the runner gets boot start, failure recovery, status, and
a graceful drain on stop.

## What changed

- **Separate service:** `vole service --role runner {install,uninstall,start,stop,status}`
  manages `VoleRunner`; `--role serve` (the default) keeps managing the forge
  `Vole` service. Service status/control and event-log source names follow the
  selected role.
- **Install options:** `service install --role runner` takes the same options as
  `vole runner` (`--remote`, `--dir`, `--repos`, `--label`, `--guest`,
  `--network`, `--memory`, `--cpus`, cache/image bounds, known-host options).
  `--remote`, `--account`, and either `--known-hosts` or `--insecure-host-key`
  are required. `--dir` defaults to `%ProgramData%\Vole\runner`, `--log-file`
  defaults to `<dir>\runner.log`, relative `--dir`, `--known-hosts`, and
  `--log-file` values are resolved to absolute paths at install time, and
  `--once` is refused because a service that exits after one job would restart
  in a loop. The installer creates the runner directory and grants the service
  account access to it and the log, like `serve install` does for its data.
- **Service account:** a user account uses the new `--password-stdin` option
  (the SCM stores the password; it never appears in the command line or argument
  list). `NT AUTHORITY\SYSTEM` and virtual accounts need no password. The docs
  state the account must be able to manage Hyper-V VMs, read/write Paca's home,
  and read the runner's SSH key.
- **Service runtime:** `vole runner` detects the SCM context and runs the same
  agent loop under a service handler. `svc.Stop`/`Shutdown` cancels the runner
  context, which stops new leases and drains in-flight jobs while reporting
  `StopPending` with checkpoints; failures go to the `VoleRunner` event source.
  `--log-file` is now a runner flag so service diagnostics go to a file instead
  of a console.
- **Docs:** `docs/deploy/windows.md` describes installing and controlling the
  runner service and stops claiming Windows is not a runner/Paca host;
  `docs/cli.md` is regenerated.

`ci/execute/paca` still needs the Windows HCS guest support from the open change
for #482/#483 before a Windows runner advertises `linux/amd64`; this change adds
the service lifecycle independently. The `docs/deploy/windows.md` edit overlaps
with #487 (which documents a Scheduled Task); the service path is the preferred
unattended setup, so #487 can be reduced/reworked after this lands.

## Verification

- `go build ./...`
- `go vet ./cmd/vole` on Windows, plus `GOOS=linux GOARCH=amd64 go vet ./cmd/vole`
  and `GOOS=darwin GOARCH=arm64 go vet ./cmd/vole`
- `go test ./cmd/vole -run 'TestPlanRunnerService|TestServiceRoleSelection|TestWindowsCommandLineQuoting|TestHelpTableIsWellFormed|TestReferenceIsCurrent|TestServiceIsWindowsOnly|TestServiceRejectsFlags'`
- `vole workflow check`
- Formatting checked against `gofmt` on LF-normalized copies (the Windows checkout uses CRLF).

The full `cmd/vole` suite on this Windows host has pre-existing failures
(image names containing `:` in temp paths, symlink privileges), and installing a
real service requires an elevated prompt that this shell does not have; the
Linux verify workflow will run the full unit suite, and the SCM install/start/
stop path should be smoke-tested in an elevated Windows session.
