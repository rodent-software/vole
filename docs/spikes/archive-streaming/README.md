# Spike D — streaming release archives out of git

**Question:** a release page wants a source tarball per tag. Do we store it, or
generate it per request from the tag? And what does generating cost in time,
memory and CPU when it happens on every download?

## Method

Three fixtures built with `-build-fixture` (the builder is in `main.go`, so the
numbers below are re-runnable on any box) plus one real repository:

| Fixture | Files | Tree | What it exercises |
|---|---|---|---|
| `fix20k` | 20,040 | 99.7 MiB (80 MiB of it incompressible binaries) | A binary release: the byte-bound case |
| `fixtext` | 40,000 | 156.7 MiB of text | A compressible tree |
| `fix100k` | 100,000 | 98.8 MiB of text | Per-file metadata cost |
| `defradb` | 2,566 | 11.6 MiB | A real repository, real pack layout |

For each, git 2.53.0 streams `git archive --format=<fmt> HEAD` to `io.Discard`
while the harness measures wall time, produced bytes, peak child RSS
(`rusage`), and time to first byte. Five runs per configuration; the table shows
the fastest, because the question is "what can this cost" rather than "what did
one noisy run cost".

Configurations: plain `tar`, `tar.gz`, `tar.gz` with `core.compression=1` and
`=9`, and `tar.zst` declared as a custom format
(`-c tar.zst.command='zstd -3 -c'`), which git pipes to without a temp file.
Concurrency levels 1/4/8 measure aggregate throughput on the same revision.

**Verification is part of the harness.** For every fixture and the real repo,
the tar stream is parsed and each regular file's content is hashed as a git
object (`blob <size>\x00` + bytes) and compared with the blob id `ls-tree -r`
reports for that path. All four report every file matched, 0 mismatched — so
the fast numbers are the *correct* bytes, not a truncated or reordered stream.
Determinism is measured by hashing the same archive repeatedly (3 runs) and
again from a fresh `git clone` of the fixture.

## Results

The binary release — this is the case that decides the design, because
compression has nothing to win:

| Configuration | MiB/s | wall s | out MiB | peak RSS MiB | TTFB ms |
|---|---|---|---|---|---|
| `tar` | **977.0** | **0.122** | 119.2 | 14.7 | 12.5 |
| `tar.gz` | 49.0 | 1.643 | 80.4 | 14.7 | 12.5 |
| `tar.gz` level 1 | 49.2 | 1.636 | 80.4 | 14.7 | 12.4 |
| `tar.gz` level 9 | 49.1 | 1.638 | 80.4 | 14.7 | 13.4 |
| `tar.zst` (zstd -3) | 685.1 | 0.117 | 80.1 | 87.9 | 23.3 |

Text trees (`fixtext` 40k files / 156.7 MiB, `fix100k` 100k files / 98.8 MiB),
where compression actually pays and MiB/s of *input* is a misleading figure —
read the wall time and the output size:

| Fixture | `tar` | `tar.gz` | `tar.zst` |
|---|---|---|---|
| `fixtext` | 0.136 s → 195.4 MiB | 0.532 s → 1.2 MiB | 0.129 s → 0.3 MiB |
| `fix100k` | 0.235 s → 195.8 MiB | 0.767 s → 2.0 MiB | 0.250 s → 0.5 MiB |
| `defradb` (real) | 0.054 s → 13.7 MiB | 0.221 s → 1.8 MiB | 0.065 s → 1.8 MiB |

Peak RSS by file count: 14.7 MiB at 20k files, 21.5 MiB at 40k, **55.0 MiB at
100k**. Time to first byte: 4.1 ms on the real repo, 12–32 ms on the fixtures,
53.7 ms at 100k files.

Aggregate throughput at concurrency 1 / 4 / 8 (MiB/s):

| Format | conc 1 | conc 4 | conc 8 |
|---|---|---|---|
| `tar` (`fix20k`) | 988.7 | 2,760.4 | 5,005.1 |
| `tar.gz` (`fix20k`) | 49.0 | 192.4 | 273.4 |
| `tar` (`fix100k`) | 845.8 | 2,848.7 | 4,240.5 |
| `tar.gz` (`fix100k`) | 2.6 | 10.3 | 14.1 |

Determinism: `tar` and `tar.gz` both hash **identically across three runs and
from a fresh clone** on every fixture — `git archive` sets entry mtimes from the
commit, so output is a pure function of the revision.

## Findings

1. **Generating a source tarball is a tens-of-milliseconds operation, not a
   build.** A real 11.6 MiB repository archives in 54 ms plain and 221 ms
   gzipped. The 100 MiB binary fixture gzips in 1.6 s; the same tree as plain
   tar takes 0.12 s. Storing a tarball would buy nothing that the tag does not
   already pin.
2. **`core.compression` is a dead knob for `git archive`.** Levels 1, 6 and 9
   produce byte-identical output — same sha256, same size, same time
   (measured on a 156.7 MiB text tree and on the 100 MiB binary tree). There is
   no cheap way to trade ratio for speed with the built-in gzip; the only lever
   is a different compressor.
3. **zstd is 14× faster than gzip at the same output size** on the binary
   fixture (0.117 s / 80.1 MiB vs 1.643 s / 80.4 MiB), for 6× the RSS (87.9 vs
   14.7 MiB). It needs no Vole code: `tar.<fmt>.command` makes git pipe to any
   binary. That also makes it an operator opt-in — git errors on an unknown
   format when the command is unset, so the default must not depend on it.
4. **Compression barely pays for binaries.** 80.4 MiB gzipped out of 119.2 MiB
   of tar is a 32% saving for 13× the CPU. For a release archive of build
   outputs, plain `tar` is the right default and gzip is a request option.
5. **Memory scales with file count, not bytes** — 55 MiB at 100k files against
   98.8 MiB of content, versus 14.7 MiB at 20k files. Streaming one archive per
   download means peak memory is *concurrent downloads × that figure*, so the
   serving path needs the same concurrency bound the push path already has.
   (The real repo breaks the per-file trend — 27.8 MiB for 2,566 files — so pack
   layout contributes too; treat any figure here as "this tree, this pack".)
6. **First byte arrives in single-digit milliseconds on a real repo**, so a
   download can start streaming immediately: no temp file, no buffering the
   whole archive, no `Content-Length` requirement.
7. **Plain tar scales to 8 concurrent streams (5,005 MiB/s aggregate); gzip
   does not** (273 MiB/s, ~34 MiB/s per stream). gzip is the only configuration
   that needs a semaphore.
8. **`git archive` emits LFS pointers verbatim.** A pointer file committed to
   the fixture comes out of the tarball as the three-line pointer text, so a
   naive source archive of an LFS repository ships shopping lists instead of
   bytes.

## Decision

- **Release source archives are generated per request from the tag, never
  stored.** Determinism (finding: identical across runs and clones) means the
  `ETag` can be derived from the tag object id plus the format, so a cache is a
  pure optimisation that cannot serve stale bytes — and it is not needed at
  54–221 ms per request for a real repository.
- **Default format is plain `tar`**; `tar.gz` is an explicit request option, and
  `tar.<fmt>.command` (zstd) is documented as the operator lever. The gzip level
  knob is not exposed anywhere, because it does nothing.
- **Bound concurrent archive requests** with a semaphore, at least for
  compressed formats: 8 gzipped streams of a 100 MiB repo cost 13 s of CPU.
- **A source archive with LFS pointers in it must say so**, or resolve them from
  the object store while streaming. Confirmed by measurement (finding 8); the
  resolve-versus-document choice belongs to the slice, not the spike.
- **Binary artifacts are not affected by any of this.** They stay in the LFS
  store, addressed by sha256, because they are uploads, not derivations.

## Caveats

- One box, one client, `io.Discard` as the sink: no network, no TLS, no proxy.
  Relative comparisons are sound; absolute throughput includes the disk cache.
- Fixtures are freshly built single-commit repos with tidy packs. The real repo's
  RSS hint says pack layout matters, and a delta-heavy history may be slower than
  any fixture here.
- `git archive` honours `export-ignore` and `export-subst` from `.gitattributes`.
  None of the measured trees use them; a repository that does would fail the
  verification pass, which is the intended behaviour — the criterion is "matches
  `ls-tree` except where the repository says otherwise".
- zstd figures use the external `zstd` binary at level 3. No other levels were
  measured, and git on this box has no built-in `tar.zst`.

## Reproduce

```sh
cd docs/spikes
go run ./archive-streaming -build-fixture /tmp/fix20k -files 20000 -dirs 200 -filekib 1 -binarymb 2
go run ./archive-streaming -repo /tmp/fix20k -rev HEAD -runs 5 -conc 1,4,8 -clone-to /tmp/fix20k-clone
go run ./archive-streaming -build-fixture /tmp/fixtext -files 40000 -dirs 200 -filekib 4 -binarymb 0
go run ./archive-streaming -repo /tmp/fixtext -rev HEAD -runs 5 -conc 1,4,8
go run ./archive-streaming -repo /path/to/any/repo -rev HEAD
```
