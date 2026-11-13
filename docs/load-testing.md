# Load testing

Vole's load harness starts a real server on loopback with temporary state and
drives selected routes concurrently. Use it to compare a change or find a route's
limit; do not treat loopback results as production capacity predictions.

The harness is excluded from ordinary tests by the `load` build tag. You need a
Vole source checkout, Go, a C compiler, and the SQLite requirements in
[Build from source](install.md#build-from-source).

## Run a scenario

Measure every route for five seconds with four workers:

```sh
VOLE_LOAD_SCENARIO=all VOLE_LOAD_CONCURRENCY=4 VOLE_LOAD_DURATION=5s \
  go test -tags load,sqlite_fts5 -run '^TestLoad$' -v ./server
```

Measure clones with sixteen workers for thirty seconds:

```sh
VOLE_LOAD_SCENARIO=clone VOLE_LOAD_CONCURRENCY=16 VOLE_LOAD_DURATION=30s \
  go test -tags load,sqlite_fts5 -run '^TestLoad$' -v ./server
```

`sqlite_fts5` enables search support. Add `libsqlite3` to the comma-separated tag
list when building against system SQLite; without it, the driver uses its bundled
copy. Put every required tag on the command line because `-tags` replaces tag
settings inherited through `GOFLAGS`.

## Settings

| Variable | Default | Values |
|---|---|---|
| `VOLE_LOAD_SCENARIO` | `clone` | `all` or one scenario name below |
| `VOLE_LOAD_CONCURRENCY` | `4` | Number of parallel workers |
| `VOLE_LOAD_DURATION` | `10s` | Duration each worker keeps issuing requests |

Scenario names:

```text
clone             clone-large       blob-small        blob-limit
raw-small         raw-limit         raw-range         overview
tree              commits           compare           change
issue             activity          instance-activity home
search-code       search-find       artifact          artifact-range
site              comment
```

`comment` is the only write scenario. It exercises serialized metadata-branch
updates; use it after changing issue, review, or other metadata write paths.

## Fixtures

The harness seeds:

- `demo`: 300 commits, files at several sizes, an issue with five comments, a
  change with a 4000-line diff and review records, a release artifact, and a
  `pages` site;
- `small`: 50 commits and small files for quick clones;
- `large`: 3000 commits and one 16 MiB incompressible blob.

It builds the `demo` and `large` indexes before measurement. Clone workers use
distinct forwarded client addresses so the global HTTP concurrency limit, rather
than the per-client limit, is the one under test. Requests beyond the configured
limit should produce `503` with `Retry-After`.

## Read the results

Each scenario reports request count, throughput, p50/p90/p99 latency, HTTP
statuses, failures, and peaks for process RSS, file descriptors, goroutines, and
Git child processes.

Interpret the measurements with these limits:

- RSS and goroutines include the in-process harness and clients.
- Loopback excludes network latency and TLS cost.
- The warm-up covers index construction, not every application cache.
- Range scenarios expect `206` and only the requested bytes.
- Throughput for the serialized `comment` scenario should remain bounded as
  concurrency rises; investigate rising errors or collapsing throughput.

## Add a scenario

Scenarios live in `server/load_test.go`. Add a scenario name and step function;
workers call that function until the duration expires. The file provides shared
fixtures, resource sampling, and reporting.

## Next

- [Configuration](configuration.md#set-resource-limits) — adjust limits from
  measurements.
- [Operations](operations.md#production-baseline) — review production resource
  and trust controls.
- `DEVELOPMENT.md` in the source repository — run ordinary tests and checks.
