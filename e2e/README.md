# Browser and visual tests

This directory holds the Playwright browser suite for the Vole web UI. It runs
against a real `vole serve` process with a throwaway instance and seeded sample
data, so HTMX swaps, client-side behaviour, and real layout are exercised instead
of only rendered HTML strings.

## Run locally

Install the pinned Playwright package and browser once:

```sh
cd e2e
npm ci
npx playwright install chromium
```

Run the functional browser tests:

```sh
npm test
```

Compare the rendered pages against the committed visual baselines:

```sh
npm run test:visual
```

Update the baselines after an intentional UI change (the baselines live in
`e2e/baselines/`):

```sh
npm run update-snapshots
```

Capture the curated UI screenshots for visual review:

```sh
npm run capture
```

Screenshots, `manifest.md`, and `visual-report.md` are written under
`e2e/artifacts/ui-screenshots/`; that directory is generated and ignored by
git. `visual-report.md` compares each capture with its committed baseline with
the same tolerance as the visual test and records diff images for mismatches.
In CI, `.vole/workflows/web-ui.yaml` publishes the directory as the named
`ui-screenshots` artifact, and the separate `visual` job checks the committed
baselines. `.vole/workflows/ui-review.yaml` sends the successful browser run's
artifact to lemming's dedicated UI reviewer, including the generated report.

## How it works

`scripts/start-server.sh` builds `vole` and `e2e/fixture`, seeds a temporary
instance through the fixture, and starts `vole serve` on loopback with
development login enabled. Playwright's `webServer` starts and stops that
script automatically. The fixture writes the seeded IDs and URLs to
`e2e/.tmp/fixture.json`, which the tests read.

`e2e/fixture` seeds:

- a private `demo` repository owned by `dev` (instance admin) with `mira` as a
  maintainer;
- `main` and a `feature` branch with changed files and two commits;
- an open issue with a comment and a closed issue;
- a change request with a `changes_requested` review, one open finding with a
  reply, one resolved finding, and a discussion comment.

The test user is `dev`, signed in through the loopback-only development login
configured by the fixture. The real CLI and configuration validation still run,
but the instance is disposable and must never be copied to a real deployment.

Environment variables:

| Variable | Default | Purpose |
|---|---|---|
| `VOLE_E2E_PORT` | `18080` | Loopback port for the test server |
| `VOLE_E2E_FIXTURE` | `e2e/.tmp/fixture.json` | Fixture metadata output/input path |
| `VOLE_E2E_TMP` | `e2e/.tmp` | Temporary build/instance directory |
| `VOLE_E2E_EXTERNAL` | unset | Set to `1` to reuse an already-running server |
| `VOLE_E2E_BASE_URL` | `http://127.0.0.1:$VOLE_E2E_PORT` | Base URL for an external server |
| `VOLE_E2E_SCREENSHOTS` | `e2e/artifacts/ui-screenshots` | Screenshot output directory |

The fixture writes a fresh instance on every run, including a fresh metadata
branch and ULIDs, so tests should always load IDs from the fixture JSON rather
than hard-coding them.
