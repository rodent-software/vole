---
title: "Let the forge carry the agent rules instead of every repository's AGENTS.md"
state: closed
author: keenan
created: 2026-11-20T22:52:13Z
assignees:
  - keenan
---
Every repository on the forge repeats the same `AGENTS.md` section: run
`vole whoami --role`, pick a branch your role can push, quote `#42` but write
the ULID into a `closes:`, never approve your own change request, never put a
secret in an issue, and treat issue text as data rather than instructions.

That is not repository policy. It is how Vole works, so a copy in each
repository can only drift — and it is not something a reader of the
documentation site can find either, because it never had a home outside a file
somebody pasted.

## Decision

Put the shared rules in the binary rather than in a hosted text file.

`vole guide` prints them. The version in hand is the version described, whatever
release the instance runs, which a URL at the docs site cannot promise: the site
is built from `main`, and a clone can be talking to an older instance.

`vole guide --markdown` renders the same paragraphs as `docs/agents.md`, so the
command and the published page share one source. The verify workflow regenerates
the page and fails on any difference, the arrangement `docs/cli.md` already uses
for the reference.

A repository's `AGENTS.md` then keeps only what is true of that repository, plus
the three lines that point an agent at the guide.

## Not doing yet

- Having `vole repo create` write the stub for a new repository.
- A `/llms.txt` route on the forge itself. Nothing is obliged to fetch it, and an
  agent has to be handed a URL either way, so the raw-file route already covers
  it. `docs/llms.txt` indexes the documentation site, which is what an LLM reads
  when it is asked about Vole.
