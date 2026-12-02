---
title: "A refused git command prints a protocol error instead of the reason"
state: closed
author: keenan
created: 2026-12-01T18:57:58Z
assignees:
  - keenan
---
A refused git command prints a protocol error instead of the reason

## What

Every refusal in the SSH exec path is written to the channel's standard output
(`server/ssh/server.go:557`, the `refuse` closure) and then the session exits 1.
That is right for Vole's own verbs — the admin CLI reads the channel body — but it
is wrong for `git-upload-pack` and `git-receive-pack`, where the client is git
reading a pkt-line stream. The sentence becomes the first four bytes of the
protocol and git drops it:

```
$ git clone ssh://git@forge.example.com:2222/nope.git
Cloning into 'nope'...
fatal: protocol error: bad line length character: vole
$ echo $?
128
```

The same happens for a push to a repository that does not exist, and for every
refusal that reaches this path: an invalid repository path, a busy git-process
slot, a run credential naming another repository, unreadable access rules. Git
never shows `vole: repository "nope" not found`, so an operator learns nothing
from the failure.

Reproduced against a Windows Server 2022 guest, but nothing here is
platform-specific; a Linux instance behaves the same.

## Why it matters

- The message is the only thing that tells an operator the difference between a
  missing repository, a private one, and a server under load.
- A refused clone or push looks like a broken server rather than a permissions
  answer, which is the opposite of what `refuse` was written for (its comment
  says replying false at the request layer would lose the reason).
- It hides the deliberate "same shape as a missing repository" rule: a private
  repository must be indistinguishable from a missing one.

## Fix

Route the sentence by verb, because the two audiences read different streams:

- For `git-upload-pack` and `git-receive-pack`, write to `ch.Stderr()` (the SSH
  extended-data stream, which git prints as `remote: …`) and exit 1 without
  writing anything to the channel body. Git then prints:
  `remote: vole: repository "nope" not found`, followed by its normal
  `fatal: Could not read from remote repository.`
- For Vole's own verbs (`vole-admin`, `vole-whoami`, `vole-runner`, …), keep the
  message on the channel body: the CLI parses it from there.
- The verb is known before any refusal that matters, because `exec` splits the
  command first. The two pre-parse refusals (oversized and malformed command)
  cannot know it from `argv`, so decide from the raw command's first word; a git
  client always sends `git-upload-pack` or `git-receive-pack` as that word.
- Refusals raised later inside the git path (`server/ssh` write/read rules,
  `merge.go`, hooks) should use the same helper so a new refusal cannot pick the
  wrong stream.

## Acceptance criteria

- `git clone` and `git push` against a missing or inaccessible repository print
  `remote: vole: …` with the real reason, and not `protocol error: bad line
  length character`.
- Vole's own verbs keep their current output and exit codes, including the merge
  and channel commands whose messages are asserted in tests today.
- A test covers both git verbs: the refusal bytes appear on the session's stderr,
  the stdout stream is empty, and the exit status is nonzero. An integration test
  with a real git client asserts the client's stderr contains the sentence.
- `vole workflow run verify` passes.
