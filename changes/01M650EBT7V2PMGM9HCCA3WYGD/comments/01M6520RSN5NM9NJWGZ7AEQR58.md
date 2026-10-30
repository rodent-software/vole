---
author: keenan
created: 2026-10-30T00:05:40Z
reply_to: ""
---
Final head `257e0d8`; live instance deployed.

- Run page is now one logs card: a job-output accordion plus one accordion per step. The steps table is gone.
- The job output polls `/log?attempt=N&after=<offset>` once a second while the run is open and running, appends text nodes, follows only while the log is not final, and switches its state label to complete on `X-Log-Final: 1`. Step accordions load their slices once, on first open.
- Running steps say waiting, not running: the runner does not report step boundaries until the record arrives. They become exact on refresh after finish; the job output is the live signal.
- The old byte-count bar was removed; attempt chips appear only when there is more than one attempt.
- Migration/deploy: 128 old LFS logs copied to `data/logs`, `run_logs` rebuilt, `257e0d8` installed, services restarted. The live verify run `01M651PVA9149WK0J7RK81TWMK` streamed attempt 2 and finished with `X-Log-Final: 1`; old logs serve from files.
- Backups: `runs-pre-logs-20261029-170032.db`, `runs-post-logs-20261029-170333.db`, `logs-post-20261029-170333.tar.gz`.

The endpoint and partial serving are covered by `TestRunLogStreamsWhileTheJobRuns`; the browser polling itself is syntax-checked but not driven by a headless browser test.
