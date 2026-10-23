# Spikes

Throwaway experiments that settle a question before the design depends on it.
Each has its own `main.go` and a README with method, measurements, and the
decision it produced. Nothing here ships; the code exists to be re-run.

| Spike | Question | Verdict |
|---|---|---|
| [ref-cas](ref-cas/README.md) | Can metadata be commits on sidecar refs, and at what rate? | Yes. Sharded + batched: 6,966/s at 2k entities, 25,637/s at 20k. A single ref is 30/s and decays. |
| [smart-http](smart-http/README.md) | Is `git http-backend` as a subprocess correct and fast enough? | Yes. Hook messages propagate, aborts are clean. 1 GiB push peaks 1.13 GB RSS — needs a size cap. |
| [tree-serving](tree-serving/README.md) | Can sites be served straight from git trees? | Yes. Cold 1.2 ms p50 from git; 170k req/s warm with an 18 MiB cache. No export step needed. |
| [archive-streaming](archive-streaming/README.md) | Can release tarballs be generated per request instead of stored? | Yes. Real repo 54 ms plain / 221 ms gzipped, byte-identical across runs and clones. gzip is 14× slower than zstd and its level knob does nothing. |
| [issue-frontmatter](issue-frontmatter/README.md) | Is YAML frontmatter a cleaner on-disk format for issues than `meta.json` + `description.md`? | Yes. 25 → 10 changed lines over the same six edits; always-quoting the writer removes the title edge cases instead of policing them. Drop `updated`, which alone was 11 of the 21. |

Run any of them with:

```sh
go run ./ref-cas -n 2000
go run ./smart-http -sizemb 1024
go run ./tree-serving -files 10000 -conc 16 -reqs 4000
go run ./archive-streaming -build-fixture /tmp/fix -files 20000 -dirs 200 -binarymb 2
go run ./archive-streaming -repo /tmp/fix -rev HEAD
go run ./issue-frontmatter -mode probe
go run ./issue-frontmatter -mode diffs
go run ./issue-frontmatter -mode diffs -no-updated
```

Shared conventions worth keeping if these are ever rewritten:

- **Verify, don't trust the throughput number.** Every spike ends with a pass
  that counts what actually landed in the repo. That check caught a harness bug
  that silently dropped 83% of writes in ref-cas.
- **A scenario that can't fail is not a test.** Two smart-http scenarios
  initially reused objects already on the server, so nothing transferred and the
  numbers were meaningless. Push to a fresh repo when measuring transfer.
- **Label measured vs inferred.** The READMEs say which numbers came from a
  counter and which are explanations.
