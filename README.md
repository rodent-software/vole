# Vole

A small but powerful software forge built on Git.

## About

Vole turns a git repo into a fully functional software forge.

- CI / CD workflows that run anywhere
- Replicated issues, change requests, and ACLs stored as git objects
- Integrated LFS support for release artifacts and CI / CD logs
- Every repo is a hosted website for landing pages and docs
- One auditable path: keys authenticate every push, one gate decides, one log records what
  it decided

## Roadmap

See [docs/roadmap.md](docs/roadmap.md) for the phased implementation plan.

## Status

**Phases 1–6 are implemented.** Vole is a working forge: writes go over SSH and are
authenticated by your key; reads are open.

Working today:

- `git push` / `fetch` / `clone` over SSH, authenticated by a registered SSH key.
  There is no password, token, or session anywhere in the system
- A read-only web interface for public repositories, with no login
- Anonymous HTTP clone for public repositories (useful for CI, or a network that
  blocks port 22)
- Per-repo roles (read / write / admin) stored in the instance database beside the
  roster, keyed by account id, so a rename or a re-import does not disturb them and
  the one backup that holds the accounts holds the rules that name them
- Policy enforced in `pre-receive`, so a rejected push moves no refs at all
- Protected refs, per-blob size limits, and a push cap enforced by git's own
  `receive.maxInputSize`
- The user roster lives in one SQLite database, `data/users.db`: an account is a
  stable id plus a mutable name, with its SSH public keys, and a retired name is
  never issued twice. The same file holds each repository's access rules, keyed by
  account id — they are names for accounts, so they belong with the accounts. Nothing stored is secret. A running instance re-reads the
  database every few seconds, so `vole user add-key` or `vole user retire` applies
  without a restart and revocation takes effect the same way; an append-only
  `data/audit.log` records every change. A clone has no copy of the roster — the
  CLI reads the id/name map it needs over the same SSH key it pushes with
- Issues and change requests stored as files in the repository on the `vole`
  branch, validated at push time and rendered read-only on the web
- Review as a git artifact: an approval names the exact commit it reviewed, and
  `git push` is the merge, gated by `pre-receive`. The web shows the review: a commit
  page with its patch, and a change request with the diff that would land
- CI: workflows in `.vole/workflows/*.yaml`, validated by the push that introduces
  them. A push queues jobs; `vole runner` leases one over SSH with the same key, runs
  the shell steps, uploads the attempt's log and commits its record. A job can declare `artifacts:`
  (path patterns), which the runner uploads and the run page serves. Protected
  branches can require green checks as well as approvals. One runner pool serves
  every repository on the instance, an idle runner parks on the queue instead of
  polling it, a newer push cancels the queued builds of the one it replaced, and
  `/runners` shows who is connected, what each is building and how much is waiting
- LFS: large files stay out of the git object database and live in one
  content-addressed store per instance. Uploads ride the SSH key
  (`git-lfs-transfer`); downloads come through the HTTP clone URL, anonymously for a
  public repository. A pointer whose object is missing fails the push that introduced
  it, and `vole gc` sweeps what nothing reaches
- Releases are tags: the tag message is the notes, `.tar` / `.tar.gz` are generated from
  the tagged tree per request (with an `ETag` from the tag object and a `304` for repeat
  downloads), and binaries travel as LFS pointers on the `vole` branch — `vole release
  attach` uploads them over the same SSH key and the store keeps one copy of identical
  bytes. `vole release create` writes the annotated tag; `git tag -a` does the same thing
  without the CLI
- Repo create / rename / delete from the CLI
- A derived SQLite index that can be deleted and rebuilt from the repos
- Static sites: a repository's `pages` branch is served as a website at
  `<repo>.<pages_domain>`, straight out of git — no export step, ETags from blob
  shas, `304`s for unchanged pages. `vole pages deploy <dir>` publishes a build
  directory as a snapshot, `status` reports what is live, `unpublish` takes it down
- One secret on disk: the SSH host key. Nothing the instance writes is signed, because a
  statement only the box can check is worth nothing to anyone else

Not yet: retention for run artifacts (they live as long as the run does).

### The trust model

One model, everywhere: **identity is established cryptographically at the SSH handshake
and resolved to an account by the roster; every decision about that account is made at one
boundary (`pre-receive`) and written to one append-only log (`data/audit.log`).** Nothing
else in the system claims to prove anything.

So `git commit -S` is not required and not checked: a signature would restate the
handshake, it cannot bind a signature to an author (git's verifier reports a principal, not
a committer), and making it mandatory would tax every contributor to authenticate the least
contentious artefact in the system. The same goes for approvals, comments and CI results —
each is attributed by the account whose key pushed it.

What that buys is coherence rather than offline proof: a clone of a repository cannot, by
itself, show who pushed what. What the instance owes in exchange is a complete record, so
every accepted push is logged with its actor, and so is every privileged act —
force-pushes, lock overrides, release rewrites, merges through review and roster changes.
The trade is written down in the roadmap, and it is the wrong one for an instance that gets
mirrored somewhere its operator does not control.

## Try it

```sh
go build -o vole ./cmd/vole

./vole init --dir .                       # config + data/users.db
./vole user create you
./vole user add-key you --key ~/.ssh/id_ed25519.pub
./vole repo create demo --owner you
./vole acl default demo read              # publish: 404 until you do this
./vole serve                              # ssh :2222, http :8080
```

Then push with your key, and read without one:

```sh
git clone ssh://git@127.0.0.1:2222/demo.git     # read/write, key required
git clone http://127.0.0.1:8080/git/demo.git    # read only, no credentials
```

Repositories are private by default. A private repo is a `404` on the web and
over HTTP — not a `403` — so the read-only surface never confirms that it exists.

Nothing in the configuration knows where the instance is reachable from outside,
so tell it once if the web is served through a proxy or another address:

```toml
public_url = "https://forge.example.com"   # optional; the CLI prints links to it
```

## Extending Vole

The forge is also a Go library. The public packages are grouped by
responsibility, and a tool can talk to an instance or embed one without shelling
out to `vole`:

- `client` — the clone side: metadata branch writes, the roster and `whoami`
  SSH verbs, object transfer, review helpers, and site deploys
- `core/id`, `core/git`, `core/lfs` — shared primitives and storage
- `forge` — instance lifecycle and administration; `forge/config`,
  `forge/identity`, `forge/access`, `forge/repo`, and `forge/index` are its stores
- `metadata` — everything on `refs/heads/vole`: issues, requests, releases,
  comments, approvals, and their validation
- `ci` — workflow validation and the queue (`ci/runs`); `ci/agent` is the
  embeddable CI agent, used as `agent.Run`
- `server` — listeners and wiring; `server/ssh`, `server/githttp`,
  `server/web`, `server/pages`, and `server/hook` are the edge adapters

`cmd/vole` stays a CLI: it parses git-style flags, chooses a command, and prints
the result. Logic that more than one caller needs lives in the packages above.

## Filing an issue

An issue is one file on the `vole` branch. No client tooling is required:

```sh
git switch --orphan vole
ID=01M5JR2JK29KKMAA1T9MDNTPBP                 # any 26-char ULID; unique per issue
mkdir -p issues/$ID
cat > issues/$ID/issue.md <<'MD'
---
title: "Nothing renders on the docs page"
state: open
author: you
created: 2026-10-22T21:30:00Z
labels:
  - bug
---
Steps to reproduce...
MD
git add -A && git commit -m "issue: docs page blank" && git push origin vole
```

The head is frontmatter, the rest is the body. That shape is the reason the
format exists: closing an issue changes one line, adding a label adds one line,
and `git blame` still attributes the title to whoever wrote it. Free text
(`title`) is always double-quoted, so a `#` or a leading `-` cannot change what
it means; a title typed without quotes that YAML would read differently is
refused by name rather than stored as something shorter.

That branch holds Vole's metadata and is deliberately narrow:

- Only `issues/` and `requests/` may appear in it; anything else is rejected at
  push.
- History must be linear. Merge commits are refused, so `git log vole` reads as
  a list of changes rather than a graph.
- Force-pushing it requires repo admin and is written to `data/audit.log`, because
  rewriting history is a redaction tool, not a normal operation.
- If someone else pushes first, `vole issue new` re-applies your change on the new
  tip and retries; you do not have to resolve anything by hand.

The id must be a ULID (26 characters, Crockford base32 — uppercase, no `I`, `L`,
`O` or `U`). A UUID is not one and will be rejected.

Or use the CLI, which is the same thing with the paperwork done:

```sh
vole whoami                                   # which account your key is; no guessing
vole issue new --title "Nothing renders on the docs page" -m "Steps..." -l bug -a wilbur
vole issue comment -m "Also affects search" 01M5JR2JK29KKMAA1T9MDNTPBP   # prints the comment id
vole issue edit-comment 01M5JR2JK29KKMAA1T9MDNTPBP 01M5N1PRC4GJPZNEEG8PR8J4D6 -m "Corrected."
vole issue rm-comment 01M5JR2JK29KKMAA1T9MDNTPBP 01M5N1PRC4GJPZNEEG8PR8J4D6
vole issue edit 01M5JR2JK29KKMAA1T9MDNTPBP --title "A better title" -l bug -l docs
vole issue assign 01M5JR2JK29KKMAA1T9MDNTPBP wilbur
vole issue unassign 01M5JR2JK29KKMAA1T9MDNTPBP wilbur
vole issue close 01M5JR2JK29KKMAA1T9MDNTPBP
vole issue list --state open -l bug --assignee wilbur --format '%(shortid) %(title)'

vole issue show 01M5JR2JK29KKMAA1T9MDNTPBP     # a prefix is enough
```

An assignee is a roster account name, so it is held to the same rule an account
name is (lowercase letters, digits, `-` and `_`) and a value that could never be
one fails the push that introduced it. The name is stored as written rather than
resolved to an account id: names are never reissued, so an assignment keeps
meaning the same person after a rename, and the file stays readable in a plain
clone.

Options follow git's conventions: `--long value`, `--long=value`, `-o value`,
`-ovalue`, repeatable `-l`, `--` to end option parsing, and `-h` for usage.
Options may come before or after arguments, as in git itself — both
`vole issue comment -m text <id>` and `vole issue comment <id> -m text` work — and a
usage mistake exits 129, as git does.

The CLI writes the files, commits to the `issues` branch, validates locally and
pushes. Its author is the account your key resolves to — the CLI asks the instance
once (`vole-whoami`) instead of trusting `git config user.name`, which on a normal
machine is a real name that is not an account name. There is no `--author` flag to
get wrong.

A repository with no configured remote works too: `git init` in an empty directory
and pass the URL.

```sh
git init bug-report && cd bug-report
vole issue new --title "the docs page is blank" --remote ssh://git@forge.example.com/demo.git
```

`#<ulid>` in a body links to that issue, and commits whose message mentions an id
are listed as backlinks on the issue. The list page filters by state, label and
assignee, and searches titles and bodies. When `public_url` is set, `new` and
`comment` print the page they wrote, and the comment link lands on that comment.

A comment is `issues/<id>/comments/<ulid>.md` with `author` and `created`
frontmatter. Closing an issue is editing `state` to `closed`. The push is
rejected with the offending path named if the tree does not match the format, and
every issue is a normal commit you can `git log`, `git blame` and merge.

Editing is a commit, not a special operation. Rewriting a comment's body keeps
its file, so `git log -p -- issues/<id>/comments/<ulid>.md` is what it used to
say; deleting one removes the file, and the text stays in history. Neither adds
an `edited` field — the commit that changed the file carries the time.

A comment belongs to whoever wrote it: `pre-receive` compares the author recorded
on the **old** blob (the one that was validated when it landed) against the
account the SSH key resolved to, so only that person can change or delete it, and
editing the author line in the same push does not help. A repo admin may override
— a thread written by someone who has left is otherwise unrepairable — and that
override is written to `data/audit.log`. The issue's own file is not covered:
closing, relabelling and assigning somebody else's issue is triage, not
authorship. Deleting is not redaction; redaction is still an admin force-push.

## Reviewing a change

Review is a git artifact, not a web session. An approval records the exact commit
that was reviewed, so a branch that moves after approval is not approved any more.
Because `git push` is the merge, the gate lives in `pre-receive` and there is no
write surface to authenticate:

```sh
# the author pushes a branch and opens a request
git push origin feature:refs/heads/feature
vole request new --title "Retry on timeout" --base main --head feature -m "Rationale."

# an approver reviews that commit and approves it
vole request approve <id> --as <your-name>

# the author lands it; the hook checks the approvals match the new tip
git push origin feature:refs/heads/main
```

The request page shows what would land — the diff against the merge base, the CI
checks for the head, how many approvals are required and who has approved which
commit — so a review does not start with a clone. It also answers the one question a
diff cannot: whether the branch still **merges** ("this branch no longer merges into
main cleanly: `code.txt`"), computed with `git merge-tree` in memory, so a branch that
needs a rebase is visible before anybody approves it. That answer is shown, never
enforced, and it is left out entirely when the question cannot be asked — a base
branch that no longer exists, or a head that was never pushed. The push is refused
unless the new tip *is* the approved commit, or is a
merge whose parents are the branch tip and the approved commit. That second shape is why
"merge, then push" works while "append a commit and call it approved" does not.

`vole request show <id>` prints the same `merge:` line from a clone, and says so when
the head is not in the clone rather than guessing.

A request can be discussed, and the discussion is a normal pushed file — the same
shape as a comment on an issue:

```sh
vole request comment <id> -m "Does this hold for the empty repository case?"
vole request comment <id> -m "Good catch, amended."     # prints the comment id
vole request edit-comment <id> <comment-id> -m "Rephrased."
vole request rm-comment <id> <comment-id>
```

A comment belongs to whoever wrote it: only that account can change or delete it,
and an admin override is audited. The thread shows on the request page with an
anchor per comment (`#c-<ulid>`), so a remark can be linked.

A comment can also point at a line, on either side of the diff:

```sh
vole request comment <id> -m "this drops the check" --path internal/auth.go --line 88
vole request comment <id> -m "and this was the old line" --path internal/auth.go --line 88 --side old
```

The anchor records the *content* that was reviewed (the blob id), not the line
number, so the comment stays attached to what it was written about: the request page
marks the line while the file is unchanged, and marks the comment "the file has
changed since this comment" once it moves. The CLI needs the commits in the clone —
it prints `git fetch` rather than writing an anchor it cannot compute, and it
refuses a line past the end of the file.

```sh
vole acl protect demo refs/heads/main   # protect a branch
vole acl approvals demo 2               # require two approvals (default 1)
vole acl approvals demo 0               # back to admin-only
```

Admins can push a protected branch directly. Every merge is recorded in
`data/audit.log` with the request id and approvers.

An approval can only be written by the person it names: the hook compares the path
to the SSH identity the server resolved from your key, so `approvals/keenan.json`
cannot be created *or edited* by anyone else, and only keenan can withdraw it (an
admin can, and that is audited). The names in the frontmatter — `author` on an
issue or request — are display fields and carry no authority; the approval path is
the only name that decides who may land a commit.

### Locking

A file git cannot merge — art, audio, a model, a level — can be reserved before somebody
edits it. `git lfs lock` works over the same SSH connection as everything else, and while
a path is held, a push that changes it is refused:

```sh
git lfs lock art/hero.psd          # now nobody else's push can change that path
git lfs unlock art/hero.psd        # released
git lfs locks                      # who is holding what
```

The refusal is enforced by the server, not by the client's pre-push hook, so it holds for
a plain `git push` too. An admin can push past a lock, and that override is written to
`data/audit.log` — otherwise a lock whose holder has left would make a path unpushable
forever. `/r/<repo>/locks` shows what is held.

Locks are not part of a clone: they live beside the roster in `data/users.db`, because
they are ephemeral state that must not be resurrected from history.

## LFS

Large files live in a content-addressed store outside git, one instance-wide pool with an
object stored once however many repositories refer to it. Objects move over the SSH
connection that carries the push, so there is no token and no second endpoint:

```sh
git lfs install && git lfs track "*.psd"
git add .gitattributes art/hero.psd && git commit -m "add the hero art" && git push
```

An object is only fetchable through a repository that actually holds it: knowing a sha256
is not enough, because each repository has its own view of the store. `vole gc` reconciles
those views from the refs and sweeps what nothing refers to, so it is also the repair
command — and an instance that stored objects before this existed links them on first
boot.

For files git cannot merge, see [Locking](#locking).

## CI

Workflows live in `.vole/workflows/*.yaml`, are validated by the push that introduces
them, and run on a runner you start anywhere:

```yaml
version: 1
on:
  push:
    branches: [main]
jobs:
  build:
    runs-on: [linux, arm64]  # only a runner carrying both labels takes this job
    steps:
      - name: test
        run: go test ./...
      - name: build
        run: make dist
    artifacts:
      - path: dist/*
    pages:
      path: site/            # publish this directory as the repository's site
```

```sh
vole runner --remote ssh://git@host:2222      # long-poll; --once runs one job
```

A push that touches a workflow queues one run per job, pinned to the commit *and* to
the workflow file's blob, so editing the workflow afterwards cannot change what a
queued run executes. `on.push.branches` filters branch pushes and `on.push.tags`
filters tag pushes: a workflow with neither runs on every branch, and one that says
`tags:` runs *only* on tags, because naming your trigger is naming it.

The queue follows the refs, not just the push notification. A push is delivered by the
hook in well under a second, and every 30 seconds the server also compares each branch
and tag tip against the last tip it queued — so a push whose notification was lost (a
crash between the ref update and the hook's write) still runs. Deleting `data/runs.db`
loses the attempts that were in flight: the queue is rebuilt from the refs (each
current tip is queued once, since the notes about what had been queued went with the
file), and `vole index rebuild` brings the finished history back from the records on
each repository's `vole` branch. Pushing again cancels the *queued* runs of the commit
it replaced — never a running one — and one runner pool serves every repository: an
idle runner parks on the lease instead of asking again, and the lease prefers the
repository with the least work in flight. `max_jobs_per_repo` bounds how much of the
pool one repository may occupy, when ordering is not enough.

`runs-on` names the machine a job needs, as one label or a list, and a job goes only to
a runner that carries *every* label it asks for (extra labels on the runner are fine).
A job with no `runs-on` runs anywhere, which is what every job did before targeting
existed. The labels are a claim by the runner about itself, not a permission:

```sh
vole runner --remote ssh://git@host:2222 --label linux --label arm64
vole runner --remote ssh://git@host:2222 --repos demo --repos docs   # only these
```

`--repos` is the other direction and is *not* a claim: it narrows what the account's
runner allowlist already grants, and the server applies the intersection, so the worst a
runner can do is take less work than it was allowed. A filter that matches nothing is
refused at startup rather than presenting as a healthy idle runner.

`/runners` is the page for "why has my build not started": the connected runners and
what each takes, the job each is building (or that it is waiting for one), and how much
each repository has queued and running — including whether it is at its
`max_jobs_per_repo` cap. It follows the same visibility rule as everything else, so a
runner building a private repository is not shown.

### Releases built by CI

A tag push is a release build. Mark the artifacts `release: true` and the run commits
them as that tag's release artifacts — the same pointers `vole release attach` writes,
so the release page, the ETags and the immutability rules are unchanged:

```yaml
version: 1
on:
  push:
    tags: ['v*']
jobs:
  release:
    steps:
      - name: build
        run: make dist
    artifacts:
      - path: dist/*
        release: true
```

```sh
git tag -a v1.0.0 -m "first release"     # a release needs notes and a tagger
git push origin refs/tags/v1.0.0         # the runner builds and publishes
```

The metadata commit names the build (`release: v1.0.0 artifacts from run 01M5...`), so
`git log vole` says which run shipped the bytes. A lightweight tag is refused at the
publish — `git tag -a`, not `git tag` — because a tag with no message has no release
notes and no tagger. A run for a tag never counts as a branch's required check, even
when the tag points at that branch's tip. The runner leases a job over the same SSH key you push with,
checks out the commit, runs the steps with per-step timeouts, and uploads the
attempt's log to the object store before reporting the exit code and the log's
object id. Nothing is streamed: a log the server assembled would be a log the
server wrote, and the runner is the party that can be held to it. `/r/<repo>/runs/<id>/log`
serves it, `?attempt=N` picks one attempt out of a retried job, and an attempt whose
runner was killed has no log at all.

A runner publishes every result it reports. When an attempt ends the runner commits
`runs/<run id>/<attempt>/` — the record (repo, ref, SHA, the workflow blob, the digest of
the pinned steps, the exit code, the finish time, who reported it and the machine) plus a
pointer to the log and one per artifact — together with any release pointers the build
published, and pushes that once. The push is what `pre-receive` checks: the account must
be on the repository's runner allowlist (`vole acl runners`), the record must name that
account, and it must describe the job that account was leased. The run page names the
account and links the commit that carries the record.

So the record is not a signed statement, and it does not need to be: attribution in this
forge is established at the push boundary, once, the same way an issue's author or an
approval's owner is — see [the trust model](#the-trust-model). What the instance owes in
exchange is the record of its own decision, which the push log keeps.

A result counts only if the host allowed the account that reported it.
`vole acl runners <demo> ci-runner-1` names the accounts whose builds this repository
believes. Names replace the list, `--add` and `--remove` change it a name at a time,
and `--clear` goes back to admins only.
Admins are implicit — they can edit the list, and a protected branch already lets them
land anything without checks — so the list is about everybody else: **a writer running
CI on their laptop does not turn a required check green.** Their result is still
recorded, and the run page says whether it counts. The same list decides who may lease
a job for the repository, since running a job executes its code.

A runner that disappears has its job requeued; after five attempts the job fails
instead of cycling forever. Protected branches can require green checks as well as
approvals.

`artifacts:` declares the files a run publishes. The patterns are expanded in the
checkout after the steps pass, uploaded over SSH into the same content-addressed
store that holds LFS objects and CI logs, and listed on the run page with a download
each:

```sh
curl -OJ http://host/r/demo/runs/01M5.../artifacts/tool-linux
sha256sum tool-linux
```

A pattern that matches nothing **fails the job** rather than publishing nothing — a
build that stopped producing the file is exactly what the declaration is there to
catch. Two matches with the same base name are refused too, so nothing is published
under a name nobody chose. The bytes are kept while the run is in the queue: `vole gc`
marks them from the queue, since nothing in git names a build output.

An artifact of a run is not a release artifact. It belongs to the run that built it,
and publishing it to a release is a separate, deliberate step (`vole release attach`),
so "latest build" and "the bytes v1.0.0 ships" are never the same link.

`pages:` deploys a directory as the repository's site, with the same snapshot rules as
`vole pages deploy`: the branch's tree becomes exactly those files, so a page deleted
from the build stops being served. The commit names the build that produced it
(`site: main from run 01M5... (6beaa53)`), so `git log pages` in any clone says what
put that tree there.

A deploy is refused when the run is no longer the newest commit on its branch — an
older build finishing late would otherwise revert the site to an older tree, and a
silent revert is worse than a failed job. The run log says so:
`this run built f1f415ec but main is at 6beaa530 now; the site was not deployed`.

Only one job per workflow may publish the site: two would race, and the winner would be
whichever runner finished last. The branch name is instance configuration
(`pages_ref`), so it comes from the server rather than from the workflow.

## Large files

Track a pattern with git-lfs as usual; the only thing that changes is where the bytes
go. Vole answers `git-lfs-transfer` on the SSH connection it already trusts, so there
is no token to mint and nothing extra to configure:

```sh
git lfs install                       # once per machine
git lfs track "*.psd"
git add .gitattributes logo.psd
git commit -m "add the logo" && git push origin main

git clone http://host/git/demo.git    # LFS objects come through the same URL
```

Repositories keep the pointer; Vole keeps the object, once, however many repositories
use it. Configure the sizes in `vole.toml`:

```toml
lfs_object_max_bytes = 2147483648   # one object; larger is refused, not spooled
lfs_warn_bytes       = 5242880      # a binary this big committed raw gets a warning
```

A push that lands a binary over `lfs_warn_bytes` without LFS is accepted with the
`git lfs track` command to fix it; a push that commits a pointer whose object was never
uploaded is refused, because nobody could check that commit out. Objects are swept
only when nothing reaches them:

```sh
vole gc --dry-run          # mark from every ref, report what is unreachable
vole gc                    # remove it (objects younger than --grace stay)
```

## Releases

A release is an annotated tag: the message is the notes and the tree is the source
tarball, so both travel with any clone and there is no release table to drift.

```sh
vole release create v1.0.0 -F notes.md
git push --follow-tags

# plain git does the same thing, which is the point
git tag -a v1.0.0 -F notes.md && git push --follow-tags
```

A workflow can build the release instead of a person attaching files by hand — see
[Releases built by CI](#releases-built-by-ci).

`/r/<repo>/releases` lists every tag and marks the lightweight ones, because a tag with
no tagger has no notes to show. The release page carries the notes, the commits since the
previous release, and two downloads:

```sh
curl -O  http://host/r/demo/releases/v1.0.0/archive.tar
curl -OJ http://host/r/demo/releases/v1.0.0/archive.tar.gz
```

Both are produced from the tag when you ask, so nothing can go stale: the `ETag` is the
tag object id, `If-None-Match` gets a `304`, and the same tag yields the same bytes on
every instance. Measured on an 11.6 MiB, 2,566-file repository: 54 ms for `.tar`, 218 ms
for `.tar.gz`, and every extracted file checks out against the tree. A repository that
tracks files with Git LFS gets a warning on the page, because `git archive` copies
pointers rather than their contents.

Binaries attach to the release the same way large files move everywhere else — over SSH,
into the content-addressed store, with a pointer committed for them:

```sh
vole release attach v1.0.0 dist/vole-linux-amd64 dist/vole-darwin-arm64
curl -O http://host/r/demo/releases/v1.0.0/artifacts/vole-linux-amd64
sha256sum vole-linux-amd64
```

Attaching byte-identical files twice stores one object and transfers nothing the second
time. Downloads carry the object id as `ETag` (so `304` works), `Content-Disposition:
attachment` with `nosniff` (an artifact never renders on the forge's origin), and Range
support, so a 100 MiB download resumes. The read rule is the clone rule: artifacts of a
private repository are `404`. Attach *after* pushing the tag, not before: the pointer is
what publishes the bytes, and a pointer whose object was never uploaded is refused by
`pre-receive` rather than advertised as a download.

Artifacts are reachable by `vole gc` because the pointers live on the `vole` branch:

```sh
vole gc --dry-run          # the published artifact is a reachable root
```

A release with artifacts is immutable from the moment they land: the server refuses to
move or delete that tag, to remove a pointer, or to re-point one at different bytes
(`pre-receive`), so a saved download keeps meaning what it said. Adding another artifact
is fine — that invalidates nothing. An admin can still repair a mistyped release, and the
override is written to `data/audit.log`.

## Hosting a site

A repository's `pages` branch is a website at `<repo>.<pages_domain>`. Nothing is
built or exported: the push moves the branch, and the next request reads the new tree.

A site is usually a build directory, so the CLI publishes one as a snapshot — the
branch's tree becomes exactly those files, which is what makes a deleted page stop
being served:

```sh
npm run build
vole pages deploy dist              # publishes dist/ to the pages branch
vole pages deploy dist --dry-run    # 12 added, 3 changed, 1 removed, nothing pushed
vole pages status                   # branch tip, commit, file count, total bytes
vole pages unpublish                # site answers 404 within a second
```

Dotfiles are published (`.nojekyll`, `.well-known/`), `.git` is skipped, and symlinks
are skipped rather than followed — a site is bytes, and a link out of the directory
would publish something the author never chose. Deploying identical bytes twice pushes
nothing. `--branch` names a different branch, which is what you pass if the operator
changed `pages_ref`.

A workflow can deploy the site too (`pages:` in the CI section below), which is the
usual arrangement: the build produces `dist/`, and the deploy is the last thing the job
does.

Plain git is the same thing, for a hand-written page:

```sh
git switch --orphan pages
printf '<h1>hello</h1>\n' > index.html
git add index.html && git commit -m "site"
git push origin pages        # live at https://demo.pages.example.com/
```

Turn it on in `vole.toml`:

```toml
pages_domain      = "pages.example.com"   # <repo>.pages.example.com
pages_ref         = "pages"               # the branch to serve
pages_procs       = 4                     # cat-file processes per active site
pages_cache_bytes = 33554432              # 32 MiB of blobs, `(commit, path)` keyed
```

A directory serves its `index.html`; a directory URL without a trailing slash
redirects. Responses carry the blob sha as `ETag` and the commit time as
`Last-Modified`, so unchanged pages cost a `304`. A private repository has no site:
there is no session for an anonymous reader to authenticate with, so it answers `404`
exactly like its clone URL does. Visibility and the branch tip are re-read once a
second, so publishing or unpublishing a site takes effect within that window.

Sites are subdomains of the instance's own domain, so they ride the certificate you
already have. Terminate TLS in front of `http_addr` and make sure the proxy preserves
the `Host` header — `Host` is the only thing that says which site a request is for:

```nginx
server {
  listen 443 ssl;
  server_name *.forge.example.com;      # the forge and every site
  location / {
    proxy_set_header Host $host;        # required: pages route on it
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_pass http://127.0.0.1:8080;
  }
}
```

## Backup

Three things, and all are small:

```sh
./vole user backup backup/users.db                     # accounts and their keys
cp data/ssh_host_ed25519_key backup/                     # the only secret on the box
cp data/audit.log backup/ 2>/dev/null                  # who added what, when
```

`vole user backup` is a consistent copy taken through SQLite, so it is safe while
the instance is running; copying `users.db` by hand can miss rows the database has
not checkpointed yet. Losing the roster means re-adding keys, not losing
repositories — nothing in it is secret, so a copied file leaks nothing.

The host key is the only secret the instance holds. Nothing is signed: not results, not
approvals, not pushes. Attribution comes from the SSH handshake, enforcement from
`pre-receive`, and evidence from `data/audit.log` — one of each, deliberately, so there is
no second path that can drift from the first.

Run everything before pushing:

```sh
./scripts/ci.sh
```
