# Spike: frontmatter as the issue format on `refs/heads/vole`

**Question.** Issues are `issues/<ulid>/meta.json` + `description.md` today. If the
metadata became YAML frontmatter on a single `issue.md`, would the diffs actually
get cleaner, and how much of YAML's syntax would the validator have to police?

**Short answer.** Yes, and almost none — if the writer always double-quotes free
text. Measured: 25 changed lines today versus 10 for the same six edits, with the
only new rule being "an unquoted title must parse back to its own text".

## Method

`main.go` has two modes.

```sh
go run . -mode probe              # 36 adversarial titles, 15 labels
go run . -mode diffs              # 7-step edit sequence, real git repos, both formats
go run . -mode diffs -no-updated   # same, with the updated field dropped
```

`-mode diffs` initialises a throwaway git repo per format, commits the same edit
sequence, and counts what `git diff --numstat` reports — not what the writer
believes it wrote. The JSON side reproduces the `meta` struct in
`internal/issues/issues.go` — field order, `omitempty` set, two-space
`MarshalIndent` — so the numbers describe the format that ships.

## Results: changed lines per edit

One issue, six edits: add a label, close, reopen, retitle, edit the body, remove
the last label.

| Edit | `meta.json` + `description.md` | `issue.md` frontmatter |
|---|---|---|
| add label | +3 −1 = **4** | +2 −0 = **2** |
| close | 4 | 4 |
| reopen | 4 | 4 |
| retitle | 4 | 4 |
| edit body | 4 | 4 |
| remove last label | **5** | **3** |
| **total** | **25** | **21** |

The label rows are the difference the format was chosen for: JSON rewrites the
previous array element to add a comma, so one label costs two lines and removing
one costs three.

Totals for a labelless issue getting its first label and losing it again:

| | JSON | frontmatter |
|---|---|---|
| add first label | **6** | **3** |
| remove it again | 5 | 4 |
| total | **11** | **7** |

### The `updated` field is most of the remaining diff

Dropping `updated` from both formats, same six edits:

| | JSON | frontmatter |
|---|---|---|
| one issue, six edits | **14** | **10** |
| first label ever | **10** | **4** |

So 11 of the 21 frontmatter lines are the timestamp, and 11 of JSON's 25. Neither
format needs it: the commit already carries the time, `git log -- issues/<id>`
answers "when did this change" per file, and the field is written by `Update`
whether or not anyone asked a question it answers.

Two smaller measured wins:

- A title containing markup survives readable. JSON writes
  `"title": "crash on a\u003cb\u003e \u0026 c"`; frontmatter writes
  `title: "crash on a<b> & c"`.
- An edit touches one file instead of two, because the body lives under the
  metadata instead of beside it.

## Results: which YAML cases need policing

36 titles through three writers: (a) `yaml.Marshal` of a struct, (b) a writer
that always double-quotes, (c) a human editing by hand and forgetting the quotes.

| | count |
|---|---|
| round-trip correctly through `yaml.Marshal` | 36/36 |
| folded onto more than one line by `yaml.Marshal` (200-char title included) | **0/36** |
| round-trip through an always-quoting writer | **36/36** |
| change value when hand-edited unquoted | 18/36 |
| …with a parse error (loud: `pre-receive` names the file) | 11 |
| …becoming empty, silently (`&anchor`, `!tag`, `null`, `~`) | 4 |
| …truncated at `#`, silently | 1 |
| …differing only by trimmed whitespace | 2 |
| rejected by the rule below | 16 |

The eleven loud ones are the YAML indicators — `: `, `- `, `*`, `%`, `@`, `` ` ``,
`{`, `[`, `>`, `|`, `?`. A hand-edit that drops the quotes on those gets a parse
error, which is the behaviour you want.

The silent ones are the hazard, and there are two shapes:

```
title: fix #12 crash        →  "fix"        a comment starts at " #"
title: &anchor              →  ""           parsed as an anchor, not a string
title: null                 →  ""
```

Only the first is real data loss — the others are a scoped title that a YAML
reader cannot see as a string. Both are caught by the rule below. The two
whitespace cases are not corruption: `New` and the validator already trim titles.

**The rule that closes it:** a title line that is not quoted must parse back to
exactly its own text; otherwise reject it and say why. Quoted lines are taken at
face value. That catches all 16 ambiguous cases (including the `#` truncation)
without a single reserved-word list, and it cannot drift from the parser because
it asks the parser.

Labels behave differently, because a label is decoded into a `string` and yaml.v3
is happy to coerce:

| label | unquoted decodes as | written by `plainSafe` |
|---|---|---|
| `bug`, `needs-repro`, `a-b_c.d` | unchanged | unquoted |
| `yes`, `on`, `no`, `off`, `y`, `n` | unchanged (YAML 1.2, string target) | unquoted |
| `123`, `1.5`, `0x10` | unchanged | unquoted |
| `null` | parse error | `"null"` |
| `~` | parse error | `"~"` (already forbidden by `labelRE`) |

So quoting only when the plain form fails to round-trip keeps 13 of 15 labels
looking exactly as they do today, and the one label a forge is likely to actually
have (`null`) is quoted automatically.

## Verdict: VALIDATED

The format is better on every measured axis, and the restrictions it needs are
narrower than expected — mostly because the writer, not the validator, does the
work by always quoting.

### What worked

- Adding and removing a label costs one changed line instead of two to four.
- One file per issue means an edit touches one path, and `git log`/`blame` per
  issue carry the whole history.
- `yaml.Marshal` never folded a 200-byte title, so `maxTitleLen = 200` survives.
- The reader can be `yaml.v3` with `KnownFields(true)`, which keeps the current
  "unknown field" rejection without a hand-written key whitelist.

### What didn't

- YAML still has a silent-truncation hole for hand-edits (`#`). It costs one
  comparison to close, but it must be written down or the hole reopens.
- `null` as a label needs quoting. Cheap, but it is a difference between two
  labels that look identical in the source.
- The `updated` field ruins the good numbers. It should go regardless of format.

### Surprises

- The biggest win wasn't YAML at all: it was dropping `updated` (25 → 14) and
  folding the body into the same file as the metadata.
- Unquoted `yes`/`on`/`no` are safe here — the YAML 1.1 boolean words only bite
  when the target is untyped. The `null`/`~` failures come from `!!null`, not
  `!!bool`.
- Library emission is the wrong tool: `yaml.Marshal` produces correct YAML, but
  the always-quoting writer is smaller, deterministic, and can refuse control
  characters instead of escaping them onto a second line.

### Recommendation for the real build

Format, replacing `meta.json` + `description.md` with one file:

```markdown
---
title: "crash on a<b> & c"
state: open
author: keenan
created: 2026-10-23T12:00:00Z
labels:
  - bug
  - needs-repro
---
It broke.

Repro: run vole.
```

- Writer: double-quote `title` always; quote a label only when `plainSafe` fails.
  Refuse control characters in titles rather than escaping them.
- Reader: `yaml.v3` decoder with `KnownFields(true)` over the fenced head.
- New validation rule: an unquoted `title` line must parse back to its own text.
- Drop `updated`. Commit time is the timestamp.
- Comments keep the format they already have; nothing about them changes.
- `requests/<ulid>/meta.json` has the same shape (`base`, `head`, `state`,
  `author`, `created`) and should move in the same change, or the branch has two
  dialects.

Touched by that change: `internal/issues/{issues,write}.go`,
`internal/requests/requests.go`, the path whitelist and hook messages in
`internal/hook/hook.go`, the format text in `internal/web/templates.go`, the CLI
sugar in `cmd/`, and the tree fixtures in the tests.

Not settled here: existing issues on a live instance need either a one-shot
rewrite commit or a release of dual-format reading. The parse and render paths are
both confined to the two packages above, so either is small.
