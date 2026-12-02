---
title: "Send a refused git command's reason to the error stream"
state: merged
author: keenan
base: main
head: 5bc57be7092ffc4b15a3694010f25ea7924a5044
head_ref: fix-ssh-git-refusal-stderr
closes:
  - 01M8SFH1TT4TS727RH8FV6XZ8A
created: 2026-12-02T17:06:53Z
merged_base: 31560d91c4e27f3fdee2652aa3b4b12b8343903d
merged_head: 5bc57be7092ffc4b15a3694010f25ea7924a5044
merged_by: keenan
merged_at: 2026-12-02T17:28:59Z
---
Fixes the refusal path for git's two pack verbs. A git client reads the
channel body as a pkt-line stream, so the `vole: …` sentence written there was
interpreted as a frame header: git printed `fatal: protocol error: bad line
length character` and threw the reason away. A missing repository, a private
one, a busy process slot and a job credential for another repository were all
indistinguishable.

## What changed

`server/ssh/server.go` now chooses the refusal stream by verb. `exec` computes
it once with `refusalStream` and every refusal on that path — including the
oversized and malformed command refusals that happen before `argv` exists, and
the repository, ACL and process-slot refusals later in the git path — goes
through the same closure, so a new refusal cannot pick the wrong stream.

- `git-upload-pack` and `git-receive-pack`: stderr (the SSH extended-data
  stream), exit 1, nothing on stdout.
- Vole's own verbs: unchanged, the channel body their CLI parses.
- The verb comes from the raw command's first word, because the two pre-parse
  refusals cannot know it from `argv`. A git client always sends one of the two
  git verbs there.

The LFS transfer path (`serveLFS`) has its own refusal closure and is left
alone; this change covers the two verbs the issue names.

## One observation about the expected output

The issue expects `remote: vole: …`. A real client prints the sentence
verbatim:

```
$ git clone ssh://git@host/nope.git
vole: repository "nope" not found
fatal: Could not read from remote repository.
```

git does not add the `remote: ` prefix to the SSH process's stderr; it inherits
that stream. The prefix belongs to protocol sideband messages, which only exist
once upload-pack/receive-pack is running, and a refusal happens before then.
The acceptance criterion that matters — the real reason, not a protocol error —
holds. The integration test asserts the sentence and the absence of
`protocol error` rather than a prefix git does not produce.

## Verification

- `CGO_ENABLED=0 go test ./...` passes.
- New tests: `TestGitRefusalGoesToStderr` (both verbs: refusal on the
  session's stderr, empty stdout, nonzero status, covering missing repository,
  invalid path, malformed and oversized commands),
  `TestVoleVerbRefusalStaysOnTheChannelBody` (a Vole verb's answer stays on the
  channel body), and `TestGitClientShowsTheRefusal` (a real `git clone` and
  `git push` against a missing repository show the reason and no protocol
  error).
- `vole workflow check` and `vole workflow run verify` pass.
