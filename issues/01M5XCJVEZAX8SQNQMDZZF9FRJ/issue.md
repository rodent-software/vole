---
title: "bug: vole admin --config loses the subcommand"
state: closed
author: keenan
created: 2026-10-27T00:36:23Z
labels:
  - bug
  - cli
assignees:
  - keenan
---
## Steps to reproduce

```sh
cd /home/keenan/Projects/rodent-software/vole
./vole admin --config /tmp/vole-demo/vole.toml account list
```

Result:

```text
usage: vole admin account <command> [options] [args]
...
vole: unknown account subcommand "--config"
```

## Cause

`cmdAdmin` handles `--config` as an admin-namespace global and then rebuilds the local argument list as:

```go
local = append(local, "--config", cfgPath)
local = append(local, subargs...)
```

so `cmdAccount` receives `--config <path> list`. `cmdAccount` expects the subcommand first (`list`) and parses the remaining arguments for `--config`, so it sees `--config` as the subcommand.

## Workaround

Use the environment variable:

```sh
VOLE_CONFIG=/tmp/vole-demo/vole.toml ./vole admin account list
```

## Fix

- Put `--config` after the resource subcommand, or
- Teach each local admin command to parse the config global before the subcommand.

Add a test that runs `vole admin --config <path> account list` and asserts it lists accounts rather than exiting with a usage error.

## Acceptance

- `vole admin --config <path> account list`, `repo list`, and `acl show <repo>` all work.
- `VOLE_CONFIG` continues to work.
