# Load testing

Vole ships a load harness that drives a real instance on a loopback port with a
temporary data directory. It runs the same server code an operator runs, behind
the `load` build tag so `go test ./...` and the verify workflow never execute it.

Use it to answer a question with a number: did this change make a route faster,
and where does it stop? The limits in [Configuration](configuration.md) were
chosen from reasoning first; a run here is what replaces that with measurement.

## One command

```sh
VOLE_LOAD_SCENARIO=clone VOLE_LOAD_CONCURRENCY=8 VOLE_LOAD_DURATION=30s \
  go test -tags load,sqlite_fts5 -run '^TestLoad$' -v ./server
```

The build needs `sqlite_fts5` beside `libsqlite3` (see
[Getting started](getting-started.md)); `-tags load` on the command line replaces
`GOFLAGS`, so both belong on it.

## Knobs

| Variable | Default | What it does |
|---|---|---|
| `VOLE_LOAD_SCENARIO` | `clone` | The scenario to run. Currently `clone`: anonymous shallow clones over HTTP. |
| `VOLE_LOAD_CONCURRENCY` | `4` | Workers driving the scenario in parallel. |
| `VOLE_LOAD_DURATION` | `10s` | How long the workers keep going. |

## What it seeds

One repository with a shape worth measuring:

- 300 commits, so history walks and the commit count cost something;
- files at several sizes: a small readme, a 1 KB text file, a 100 KB source
  file, and a 1 MiB binary;
- an issue with five comments, and a change request with five review comments
  and an approval by a second account;
- a release tag with one artifact in the LFS store.

The repository is read once before the run so its index is built outside the
measurement.

## What it reports

Per scenario: requests and throughput, latency at p50/p90/p99, HTTP statuses,
failure reasons, and the peak of process RSS, open file descriptors, goroutines,
and git child processes during the run.

## What it does not tell you

- The server runs inside the test process, so RSS and goroutines include the
  harness and its clients.
- Child processes are counted by name (`http-backend`, `upload-pack`,
  `receive-pack`). The harness's own `git clone` processes are excluded.
- Loopback has no network cost and no TLS. The numbers are a floor and a way to
  compare changes, not a prediction of a real deployment.
- A warm cache is not simulated beyond the index build: the first run after a
  restart will be slower.

## Adding a scenario

A scenario is a step function and a deadline: each worker calls the step in a
loop until `VOLE_LOAD_DURATION` expires, and the step reports the HTTP status it
saw and any failure. The seeding, sampling and reporting in
`server/load_test.go` are shared, so a new route is a `case` and a function.
