# Forge importers: mapping spike

This is a design spike, not a commitment. It compares the project models of the
forges people are most likely to migrate from with Vole's model, to decide which
providers to support first and what an importer can carry across without lying.

The short version:

- **Git history, branches, tags, and LFS map directly.** That is the bulk of a
  migration and needs almost no forge metadata.
- **Issues and comments map mostly structurally**, with real losses: numbers,
  identities, labels, extra fields, attachments, and cross-references need
  rewriting or an explicit policy.
- **Reviews and approvals do not map.** Vole approvals are credential-bound
  statements about an exact base and head. Imported upstream approvals must not
  become Vole approvals, and any still-open change needs fresh review in Vole.
- **Squash- and rebase-merged change requests do not fit Vole's merged model**
  without either a lossy historical record or a product change.
- **CI workflows, run history, ACLs/teams, secrets, wikis, packages, snippets,
  milestones, and project boards do not map.** They should be explicitly out of
  scope rather than half-imported.
- **Importers only populate new, empty repositories.** Any repository that
  already has refs or metadata is refused before writing; importers do not merge
  into or update existing work. That trades in-place resumption for much simpler
  collision and renumbering rules.
- **First providers: GitHub, then GitLab, then Forgejo/Gitea.** Bitbucket Cloud
  is a later, thinner case; SourceHut is a different patch-by-email workflow and
  should wait for demand.

## Provider shortlist and order

| Order | Provider | API model | Why this order |
|---|---|---|---|
| 1 | GitHub (Cloud and Enterprise Server) | REST v3 + GraphQL | Largest user base and richest model; defines the hard cases (reviews, review threads, forks, release assets). Enterprise Server is the same API with a different base URL. |
| 2 | GitLab (SaaS and self-managed) | REST v4 (GraphQL also available) | Second largest and structurally different: nested groups, MR discussions with resolvable threads, approval rules, link-based release assets. Different enough to test the mapping abstraction. |
| 3 | Forgejo/Gitea (including Codeberg) | REST v1, largely GitHub-shaped | Common self-hosted/FOSS choice. Close to GitHub's routes and objects, so the incremental cost after GitHub should be low; verify Forgejo and Gitea version differences rather than assuming identical fields. |
| 4 | Bitbucket Cloud | REST 2.0 | Smaller migration demand; issues are optional, releases are not release objects, and PR feedback is participants plus inline comments rather than reviews. Bitbucket Data Center/Server is a separate, older API; treat separately if requested. |
| — | SourceHut | Git + email patch workflow + separate todo tracker | Patches live on mailing lists and there is no PR object to map; defer until someone needs it. |

## Verdicts

Use these labels throughout:

- **Direct**: same object and meaning; copy as-is.
- **Transform**: representable, but needs rewriting or normalization.
- **Lossy**: representable only with dropped fields or flattened meaning.
- **Unrepresentable**: Vole has no place for it; do not invent one silently.

### What maps directly or nearly so

| Concept | Vole model | Import verdict |
|---|---|---|
| Git commits, branches, tags | Bare Git repo | **Direct.** Push the source objects; commit SHAs survive. Filter out host pseudo-refs (`refs/pull/*`, `refs/merge-requests/*`, `refs/notes/*`) and copy only `refs/heads/*` and `refs/tags/*` unless a needed review head lives elsewhere. |
| LFS objects | Standard Git LFS store | **Direct** if fetched (`git lfs fetch --all`). Vole refuses a push with a pointer whose object is missing, so LFS must be complete before or with the matching commits. |
| Repository description | One line | **Direct/transform**; trim to Vole's one-line description. Topics, website URL, and language stats are dropped. |
| Visibility | Private or public | **Transform.** `internal` maps to `private`. Source collaborators/teams are not imported. |
| Default branch | Branch name | **Transform.** Copy the branch, then set Vole's default branch. The pending `vole admin repo edit` command adds this alongside description and visibility; until it lands, use the web settings page. |
| Issue title/body/state | `issue.md` title/state/body | **Transform.** Title is capped at 200 bytes in Vole; state is only `open`/`closed` (no close reason). Provider Markdown may need link and mention rewriting. |
| Issue author/created/labels/assignees/comments | Issue and comment frontmatter | **Transform/lossy.** See identity, label, and numbering mismatches below. |
| Annotated tag with release notes | Tag object message | **Direct/transform.** GitHub/GitLab/Forgejo release body becomes the annotated tag message; GitLab/Gitea/GitHub may create lightweight tags, so an annotated tag may need to be created or rewritten. |
| Release asset bytes | `releases/<tag>/<path>` LFS pointers | **Transform.** Download and attach via the release upload path; provider metadata (uploader, content type, download count, asset label) is dropped. Tag names containing `/` cannot hold Vole release artifacts. |

### Mismatches that need a decision

#### 1. Identity and authorship {#identity}

Vole treats an account name as load-bearing: the credential resolves to the
account, and metadata authors, assignees, comment ownership, approvals, and ACLs
are all keyed by it. Vole validates an account name as lowercase letters, digits,
dash, and underscore, 2–32 characters, and does not store an email address or
display name. Source forges identify people by provider-specific user IDs and
logins, often with uppercase letters, spaces in display names, and emails that
never appear in Vole.

Problems:

- Source authors usually do not exist as Vole accounts.
- Writing the upstream login into `author:` does not create an account. It can
  collide with a real Vole account, resolve no profile, and cannot own or edit
  its own comments. The push hook only rejects author/actor mismatches for
  contributors; a maintainer push can write an arbitrary parseable name, so the
  metadata validator will not catch this mistake for us.
- Assignees and approvers are supposed to be accounts; approvals are stronger
  still and are covered below.
- Vole has no account alias table, email field, or display name, and account
  names are never reissued.

Decision needed: an explicit identity mapping (`provider/user -> Vole account`),
with a stated fallback for unmapped users. The honest fallback is a dedicated
import bot account as the author, with a provenance line such as
`Imported from <url> by <source-login>` in the body (or a side journal). Do not
synthesize Vole accounts for every upstream user.

#### Should the importer create Vole accounts? {#accounts}

Not by default, and not with provenance stored in the account bio.

Vole's account model makes auto-creation costly:

- **Names are permanent and globally unique.** An account name is fixed at
  creation and is never reused; a retired account keeps its name reserved. Auto-
  creating `alice` from a source forge consumes that name on this instance
  forever, even if the real Alice never joins, and creates collisions with
  existing or future accounts. Source logins also often fail Vole's 2–32
  lowercase-character rule and need normalization or collision handling.
- **There is no "unclaimed" or "imported" state.** A person account created
  without a key is still an active account with an enrollment invite; a bot
  requires a key and can never sign in to the browser. Active accounts appear in
  the roster/People page, count as active accounts, and can be assignable when
  they can read the repository. Anyone later given a key or invite for a
  placeholder inherits every imported item attributed to that name. There is no
  rename, merge, or alias operation to repair a bad mapping.
- **The bio is not provenance.** `bio` is owner-editable public Markdown capped
  at 2,000 characters; the model describes it as text the account wrote for
  itself, not identity. The owner can overwrite it, and there is no admin or CLI
  verb to set it today (only the account page). It cannot be the authoritative
  record of where an account came from.
- **Phantom author strings are also unsafe.** Writing `author: alice` without an
  account avoids creating a row, but later checks compare author names to
  account names: a future real `alice` could inherit edit/delete authority over
  comments and issues attributed to that string. The push boundary's contributor
  check catches some mismatches, but a maintainer import bypasses it.

Recommended policy:

1. **Explicitly map real accounts.** Operators supply a source-login → Vole-
   account file for maintainers and current collaborators. Those people are
   created or invited through the normal account flow, with their credentials
   verified by the operator, before the import. Only mapped accounts may be used
   as authors, assignees, or reviewers; mentions rewrite to them.
2. **Attribute everything else to a dedicated import bot.** Create one bot
   account per import or per provider (with a real key, no browser sign-in) or
   use the operator's maintainer account if a separate identity is not wanted.
   Put the source login, timestamp, and original URL in a provenance line in the
   item/comment body (for example, a leading blockquote) and keep the complete
   source-to-Vole mapping in the operator's journal. Unmapped assignees are
   dropped or named only in that provenance text, never silently assigned to
   someone else.
3. **If per-user historical accounts become a requirement**, add first-class
   support in Vole rather than overloading the bio: an explicit imported/
   unclaimed account status that cannot authenticate, be assigned, or satisfy
   approvals, structured origin metadata (provider, host, external id/login) in
   the identity store, and an admin-verified claim flow that attaches a real
   credential and transitions the account to active. Even then, create them only
   for users the operator chooses, not for every commenter, to avoid flooding
   the roster and reserving every name they ever used.

Reviewers and approvers need the same restraint: importing a review comment
attributed to an unmapped source user should use the import bot plus provenance
(or a mapped account when the operator confirmed it), and imported approvals
must not be created at all.

#### Per-item provenance in frontmatter {#provenance}

If imported attribution should be structured and visible in the CLI/web UI, add
one optional top-level `import` map to the frontmatter of issues, change
requests, and their comments:

```yaml
import:
  provider: github
  url: "https://github.com/owner/repo/issues/12"
  author: alice
```

A single map is cleaner than scattering top-level keys: it groups descriptive
metadata, leaves room for later fields, and preserves the flat top-level format
for native Vole content. `provider` names the source forge (including
self-hosted instances), `url` is the canonical source link, and `author` is the
upstream login or display name. The original creation time already fits in the
`created` field, and commit dates carry import timing. The map is omitted
entirely on native items; approvals never carry one.

The top-level `author` stays the actual Vole principal (a mapped account or the
import bot). The `import` map is display-only and must never participate in
ownership, mentions, ACLs, approvals, or landing checks. Edit paths must
preserve it when changing titles/bodies/comments.

This is a real public-format change, not just an extra key:

- `metadata.Decode` uses `KnownFields(true)`, so old binaries/servers reject a
  whole issue or change tree containing `import`. Ship format support before
  any importer writes these fields, or keep using a body provenance blockquote
  as the fallback.
- The typed readers/writers (`issueMeta`, `requestMeta`, and the shared comment
  struct) need a nested `Import` field, and the `Doc` writer needs nested-map
  emission with the same quoting rules as scalar fields.
- The round-trip and free-text checks currently inspect top-level keys
  (`bareValue`/`Text`); nested values need equivalent checks and limits
  (provider token, http/https URL length, single-line author text).
- The push boundary and web/CLI renderers need to validate and display the map;
  optional index fields can follow if provenance appears in lists/search.

#### 2. Numbers, IDs, and cross-references {#numbers}

Vole issues and change requests share one number sequence derived from creation
order on the `vole` branch (not stored in the file), and each entity has a ULID.
Provider numbers are per-repository (GitLab IIDs) or shared across issues/PRs
(GitHub, Forgejo/Gitea), and cannot be preserved.

Consequences:

- `#42` in an imported problem description now points at a different entity in
  Vole, or at nothing yet.
- Cross-repository references, closing keywords, commit message references, and
  links between issues and PRs all need a source-to-target rewrite table.
- The mapping contains ULIDs, which are generated locally at import time. The
  importer needs to persist this mapping outside Vole metadata for the run,
  because the optional `import` map records source provenance, not the full
  source-to-Vole ID table used for reference rewriting.
- Vole numbers can be renumbered if metadata history is ever rewritten; durable
  links use ULIDs. An importer should write ULID links internally and leave the
  human-number form for prose where possible.
- Provider-specific references to external projects should stay external URLs,
  not be mistaken for local references.

Decision needed: where the mapping journal lives (operator-local file or
SQLite database is the simplest), and the rewrite policy for unresolved or
cross-repo references. The journal stays operator-local either way; the
optional `import` map above is the proposed user-visible provenance layer. Since
the target is a new repository, the journal does not need to reconcile with
pre-existing issues or change requests, and a failed import starts over with a
new repository and journal.

#### 3. History and event timeline {#history}

Vole stores current state in files plus comments. It has no closed timestamp,
close reason, edit history, label-change history, assignment history, rename
history, reactions, subscriptions, draft transitions, or review-request events.
Its activity feed and index are derived from metadata commits and the audit log,
so imported entities appear on the branch history at import time even when
`created` carries the original creation time. A single bulk import push does not
give each item an original author's commit in Vole's audit history.

Some events can be approximated by synthesizing commits with historical dates,
but the supported writers do not expose commit dates, and the push boundary
requires each pushed change to pass validation as one tree. Treat timeline
fidelity as lossy: keep creation time, comments, and terminal state; drop or
summarize transitions.

#### 4. Reviews, approvals, and review threads {#reviews}

Vole approvals are files named after an account, naming the base branch and exact
head commit. Only the named account can write one, the author cannot approve
their own request, and only an active maintainer/admin's approval counts at the
gate. There is no `changes requested` state, no dismissal state, no requested
reviewer, no review body attached to an approval, no multi-approver rules beyond
a count, no code owners, and no resolved/unresolved thread state.

Provider models differ further:

- GitHub has review objects with states (`APPROVED`, `CHANGES_REQUESTED`,
  `COMMENTED`, `DISMISSED`, `PENDING`), a body, and a commit; a user's latest
  review supersedes earlier ones for approval purposes, and threads have
  resolution/outdated state.
- GitLab has per-user approvals and approval rules, while feedback lives in
  discussions/notes that can be resolvable/resolved; there is no single
  per-reviewer `changes requested` review object.
- Forgejo/Gitea has reviews with approve/request-changes/comment types and
  review comments.
- Bitbucket has PR participants with an `approved` flag and inline comments.

**Decision: never translate upstream approvals into Vole approvals.** An
imported approval would claim that a Vole account reviewed a commit it never
reviewed, and could satisfy a Vole landing gate. Import review discussion as
comments where identities allow it, record the original review state in prose
if useful, and require fresh Vole approvals for any request that is still open.
For historical merged/closed requests, approvals are unnecessary.

Inline comments also lose structure:

- Vole anchors one line (`path`, `old`/`new` side, `line`, reviewed `blob`).
  Providers support multi-line ranges, file-level comments, diff hunks, and
  sometimes no stable line number. Flatten ranges to a line (or a general comment
  with a file reference), and drop file-level anchoring only when necessary.
- Vole's comment `blob` is the reviewed file content at a commit; computing it
  requires fetching the referenced commit and path. Provider comments may point
  at commits not in branch history (force-pushed or fork PRs), so fetch PR head
  and commit refs before importing threads.
- Thread resolution, outdated flags, reactions, and review-thread grouping have
  no Vole equivalent. Vole computes staleness from the blob and supports one
  `reply_to` parent per comment.
- GitHub review threads can be resolved via GraphQL; comment resolution is not
  in the basic REST review-comment object. Either fetch GraphQL or accept that
  resolution state is dropped.

#### 5. Change-request semantics {#changes}

Vole models a change as a proposed head branch (or pinned commit) against a base
branch, with a branch-following `head_ref`, linked `closes` issues, and a merged
record naming `merged_base`, `merged_head`, `merged_by`, and `merged_at`. Several
upstream shapes do not fit:

- **Squash merges and rebase merges.** The landed commit is not a merge of the
  reviewed head and base. Vole's merged request and diff view assume the recorded
  head was merged into the base. A squash/rebase PR can only be imported as a
  lossy historical record (for example, closed plus a note and source URL) or by
  extending Vole's model. Do not pretend the squash commit is the reviewed head.
- **Merged/closed records with deleted branches.** Vole can hold a pinned head
  commit (empty `head_ref`), but an open request must follow a branch. Historical
  records can use a commit, while open requests need their head branch pushed
  into Vole. A contributor-owned open request must live under
  `refs/heads/contrib/<account>/...`, so an imported open PR from a fork or an
  unmapped author needs a policy (usually import it pinned/closed, not open).
- **Fork PRs.** The head commits may exist only in a fork; fetch the PR ref before
  it disappears, push the branch under a Vole-safe name, and map `head.ref` to
  that name. Provider PR refs are not source branches and must not be copied as
  ordinary branches by a mirror.
- **Branches that no longer exist / base branches missing.** Open PRs whose base
  or head branch is gone cannot be faithfully recreated. Closed PRs with missing
  branches should be imported as history only if the commits are still fetchable.
- **Draft state, labels, assignees, milestones, requested reviewers, merge
  queues, auto-merge, and merge styles.** Vole change requests have none of these
  fields. Keep draft info in the title/body only if the product wants it; otherwise
  drop or encode as a comment. Do not silently turn labels into issue labels.
- **Closing links.** Vole stores `closes:` as issue ULIDs and closes linked
  issues when a request lands. For already merged upstream PRs, the issues are
  already closed; link them only if the target issues are imported and the state
  is consistent. For open PRs, map provider closing references after all issues
  and the mapping exist. Provider text `Fixes #N` is prose, not Vole metadata, so
  it must not be relied on for the gate.
- **Reopened/closed states.** Vole supports open/closed/merged. GitHub's merged
  PRs cannot be reopened after merging, matching Vole; closed-unmerged maps to
  `closed`. Statuses such as GitLab `locked`, Bitbucket `superseded`, and draft
  state need a documented fallback.

#### 6. Vole metadata constraints {#constraints}

These are hard transforms the importer must perform and check up front. A push
rejected halfway through a large import is avoidable with a dry-run validator.

| Constraint | Limit/rule | Import impact |
|---|---|---|
| Issue/request titles | 200 bytes | Longer titles must be shortened, with the full title preserved in the body or reported. |
| Body size | 2 MiB per issue/change/comment | Providers are usually smaller, but preflight each item. |
| Metadata file size / tree | 4 MiB per file, 64 MiB total issues + changes, 20,000 files under `issues/` and separately under `changes/` | Large projects can exceed this. Preflight counts and refuse or split with an explicit policy; Vole has no paginated metadata path. |
| Labels | `[a-z0-9][a-z0-9._-]{0,31}` | Lowercase/slugify, truncate, and resolve collisions. Spaces, uppercase, emoji, and long names are common upstream. Colors and descriptions are not stored. |
| Account/assignee names | `[a-z0-9][a-z0-9_-]{1,31}` | One-character or punctuated upstream logins cannot be used verbatim; map through the identity table. |
| Branch names | Vole's branch validation | Source branches with names Vole refuses need a deterministic rename and mapping. |
| Release tags with artifacts | Must not contain `/` | Tags like `release/v1.0` can exist as tags but cannot hold Vole release artifacts; either skip assets or choose a sanitized artifact tag key (which would diverge from the Git tag). |
| Commit IDs | 40-character lowercase hex | Vole metadata anchors and request heads assume SHA-1. SHA-256 repositories are unsupported; surface that before importing. |
| Repo names | lowercase, max 63, single flat namespace, reserved names | `owner/repo` or `group/subgroup/repo` loses its namespace and may collide. Sanitize, flatten, and require a mapping for collisions. GitHub/GitLab/Forgejo allow uppercase, longer names, and reserved names. |

#### 7. Attachments and Markdown {#attachments}

Attachments are not a uniform API:

- GitHub issue/PR images are embedding URLs in Markdown (for example
  `user-attachments` or `user-images`), not an attachment list on the issue. The
  importer must parse body/comment Markdown, download authenticated URLs, attach
  the bytes to the Vole issue/comment, and rewrite links to `attachments/...`.
- GitLab uploads are Markdown references such as `/uploads/<hash>/<file>` and
  have a project uploads download API; private projects still need the token.
- Forgejo/Gitea exposes issue/release asset APIs and references them in Markdown;
  resolve those IDs/filenames to bytes and rewrite.
- Bitbucket attachments depend on the issue/PR surface and repository limits.

Markdown also carries forge-specific syntax: GFM task lists, issue/PR mentions,
`@user` mentions, code fences, embed cards, HTML, and provider-specific alert
blocks. Vole renders Markdown and turns `@name`/`#N` into local links and workflow
mentions. Rewrite recognized local references or escape/convert mentions to
external links so an import does not accidentally notify or trigger workflows.
Do not rewrite code blocks. External images/links that are not downloaded remain
external and may break if the source project goes away.

#### 8. Releases {#releases}

Vole's release is an annotated Git tag whose message is the notes, plus LFS
pointers under `releases/<tag>/<path>` for attached files. There is no separate
draft, prerelease, release name, release author, or `latest` flag; Vole channels
are server-side aliases and have no equivalent upstream.

- **GitHub:** release body, draft/prerelease flags, and assets. Import published
  releases; skip drafts by default (a draft may not even have a tag). Convert a
  lightweight release tag to an annotated tag carrying the release body, or keep
  the tag message when it already has notes. Assets are downloadable files;
  preserve base names but sanitize nested/unsafe characters and handle duplicate
  names. Pre-release/latest state is lost unless reflected in notes.
- **GitLab:** releases have a tag, name, description, and asset *links* that
  point at URLs (often job artifacts or package registry), not necessarily
  uploaded release files. Vole can attach bytes only after resolving and fetching
  each link; links that are external or expire cannot be imported. Release name
  and milestones are dropped; tag rewriting may be needed.
- **Forgejo/Gitea:** release body, draft/prerelease, and uploaded assets map
  closely to annotated tag + Vole attachments. Release tag creation may initially
  be lightweight, so create an annotated tag with the release body when needed.
- **Bitbucket Cloud:** no release object tied to a tag; there are Git tags and
  repository Downloads. A generic tag import is possible; do not fabricate
  releases from repo downloads.

Vole freezes a release while a channel targets it and has no draft API. Importing
historical tags/assets is fine; channels should be configured after migration.
Some providers allow release notes to be edited independently of Git tags; Vole
edits the annotated tag object, so editing imported notes is normal Vole
behavior.

#### 9. Explicitly out of scope {#out-of-scope}

Do not attempt these in an importer; document them as migration checklist items:

- **CI/CD configs and runs.** `.github/workflows`, `.gitlab-ci.yml`,
  `.forgejo/workflows`, `.gitea/workflows`, and `bitbucket-pipelines.yml` stay as
  inert files in the repository. Vole workflows use a different schema, Paca
  guests/images, runners, and event model. Job history/logs/artifacts are not in
  Git and are not migrated. Secrets/variables/environments are write-only or
  sensitive upstream; recreate them deliberately in Vole.
- **ACLs, organizations, teams, and roles.** Source collaborators/permissions do
  not map to Vole's instance roles plus per-repo role entries. Recreate access
  explicitly with `vole admin acl`.
- **Protected branches/rulesets/required checks.** Vole's `acl protect`,
  `acl set-approvals`, `acl checks enable`, and `require-issues` are different
  primitives. Configure them after import; do not import source branch policies.
- **Wikis, Pages sites, snippets, packages/registries, project boards,
  milestones, epics, issue types/weights/priorities, custom fields, reactions,
  subscriptions, webhooks, deploy keys, integrations.** No Vole equivalent.
- **Git LFS locks.** Server state, not repository history; not imported.
- **Provider-specific security features** (Dependabot, code scanning, secret
  scanning, signed-commit enforcement, release attestations). Vole does not verify
  commit signatures; preserve objects as-is and state that in documentation.

## Provider-specific notes and experiments

These are the fields and API behaviors a first prototype should verify against
recorded fixtures before relying on them.

### GitHub

- REST v3: `GET /repos/{owner}/{repo}`, `/issues` (returns PRs too; filter
  entries carrying `pull_request`), `/issues/{number}/comments`, `/pulls`,
  `/pulls/{number}/reviews`, `/pulls/{number}/comments`, `/releases`, release
  assets. GraphQL is preferable for batching and for review-thread resolution/
  outdated state; REST pagination uses `Link` headers. Auth: fine-grained or
  classic PAT in an environment variable/stdin. Respect rate limits and conditional
  requests.
- PR head commits from forks: fetch `refs/pull/{number}/head` (and inspect
  `heads`/`base` refs) before mapping; do not include those refs in the ordinary
  branch mirror.
- Issue/PR numbers share a sequence; links in Markdown and commit messages are
  ambiguous until the mapping table is built. Closing issue links can be derived
  from the PR body/timeline; do not infer gate behavior from prose.
- Release tags created by the API may be lightweight. Assets may have spaces or
  unicode; sanitize to Vole artifact path rules and retain the original name in
  the mapping report.
- Test cases to add to fixtures: issue with 10 assignees; PR from a deleted fork;
  review thread with multi-line comment and resolved state; squash-merged PR;
  draft release; lightweight tag with release notes; issue body with
  `user-attachments` image; label needing slugification.

### GitLab

- API v4 with project path URL-encoded (`group%2Fsubgroup%2Fproject`). Nested
  groups flatten to Vole's single repo-name namespace and need collision handling.
  Self-managed instances need configurable base URL and token header.
- Issues and MRs use per-project IIDs. MR discussions (`discussions`) contain
  notes, including system notes (`system: true`) to skip and diff notes with
  `position` (`base_sha`, `start_sha`, `head_sha`, old/new path/line, line
  ranges). Notes carry resolvable/resolved state, which Vole drops. MR
  `closes_issues` (or description references) maps closing links; MR approvals
  and approval rules do not map and must not become Vole approvals.
- Merge fields include `merge_commit_sha`, `squash_commit_sha`, `merged_by`,
  `merged_at`, and detailed merge status; merge trains and auto-merge do not
  map. Draft/WIP flag has no Vole field.
- Releases: asset links may point to external URLs or package artifacts; download
  what is reachable and report the rest. Issue uploads need URL resolution and
  auth for private projects. Epics, iterations, weights, health status,
  confidential issues, and wiki are unsupported.
- Test fixtures: subgroup project path; MR with line-range diff note and resolved
  discussion; system notes interleaved with user notes; MR with squash merge;
  release with only link assets; issue upload in Markdown; confidential issue;
  label with space/uppercase.

### Forgejo/Gitea

- API v1 routes resemble GitHub (`/repos/{owner}/{repo}/issues`, `/pulls`,
  `/releases`, issues/comments, reviews). Verify fields against both Forgejo and
  the Gitea version the user runs; do not assume every GitHub-shaped field exists
  on both. Issues and PRs may share an index sequence.
- Reviews have approve/request-changes/comment states; review comments include
  path/line metadata but differ from GitHub's full side/blob fields. PRs from
  forks need head commit fetching. Attachments are exposed by asset APIs and
  Markdown references.
- Releases have draft/prerelease flags and uploaded assets; create annotated tags
  from release bodies when tags are lightweight. Wiki/projects/packages/Actions
  are unsupported. Codeberg is Forgejo, so supporting Forgejo covers it.
- Test fixtures: issue and PR sharing an index sequence; PR with review
  request-changes; release attachment with duplicate/unsafe filename; issue
  attachment referenced in Markdown; Gitea vs Forgejo field differences.

### Bitbucket Cloud

- API 2.0 uses workspace/repository slugs; auth via app password or access token.
  Issues may be disabled (`has_issues` false); issue fields include kind/priority/
  status/assignee/component/version/milestone, many without Vole equivalents.
  Issue comments and PR comments use separate surfaces.
- PRs carry state (`OPEN`, `MERGED`, `DECLINED`, `SUPERSEDED`), participants with
  approval flags, and inline comments with `inline.path`/`to`/`from` and parent
  IDs, but no structured review threads like GitHub/GitLab. Map inline comments
  to anchors when blob/line can be recovered; drop resolution/task state.
- No release object for tags: import Git tags as tags; repository Downloads are
  not per-release assets. Pipelines configs/runs and workspace ACLs are out of
  scope.
- Test fixtures: repo with issues disabled; declined and superseded PRs; inline
  comment with parent; issue status not in Vole's open/closed model; download
  file not tied to a tag.

### SourceHut (deferred)

- Git repositories are straightforward if a mirror URL is available. There is no
  issue/PR tracker pair: todo trackers are separate, and patches are emails on
  lists.sr.ht. A faithful change-request import would have to synthesize entries
  from email threads, which is a different project. Support code mirror only if
  asked; defer metadata.

## Target repository policy {#target-repo}

**Decision: importers only populate a new, empty repository.** A migration is
not a sync. The importer can create the target repository itself, or an admin can
pre-create an empty one; either way it refuses any target that already has refs
or metadata. It never merges source refs, metadata, or ACLs into an existing
repository.

This removes decisions that otherwise need to be made per migration:

- Source branches and tags cannot collide with existing Vole refs, because the
  target has none. The source branch names `vole` (Vole's metadata branch) and
  `paca` (the artifacts branch) still collide with reserved refs, so preflight
  refuses or explicitly renames them; v1 prefers refusing rather than silently
  renaming. A non-empty target-name collision is also a preflight error: choose
  another flattened name or delete the old repository deliberately.
- There is no existing issue/change sequence to renumber around, and no existing
  metadata or comments to reconcile, attribute, or avoid duplicating.
- There are no existing repository ACLs or settings to preserve. The importer
  creates the repository with its description and visibility (private while
  metadata is imported if the source is private), and sets the default branch
  and final visibility after the pushes succeed.
- Rerunning against a populated target is refused. If an import fails after
  creating the repository, inspect the dry-run/error, delete the partial
  repository with `vole admin repo delete`, and retry. The local mapping journal
  is for reference rewriting and audit, not idempotent resume into the same
  repository.
- Repository creation and final settings are admin operations, so the operator
  either supplies an instance-admin credential for the run or creates the empty
  repository and applies final settings around a maintainer import; see the
  permissions question below.

## Proposed scope and sequence

1. **Code mirror (all providers):** create a new, empty repository with
   visibility and description (or require an operator-created empty target),
   push branches/tags and LFS, set default branch, preserve commit SHAs. Preflight
   a non-empty target, reserved refs, repo-name conflicts, and metadata limits.
   This is usable alone and covers most migrations.
2. **Issues and comments (GitHub, then GitLab, then Forgejo/Gitea):** issue
   fields, comments, attachments, labels/assignees through explicit identity and
   label transforms, reference/mention rewriting, and a local mapping journal.
   Build a dry-run report (`mapped`, `transformed`, `dropped`, limit errors)
   before writing anything.
3. **Releases:** annotated tags/notes and downloadable assets for GitHub,
   Forgejo/Gitea, and the resolvable subset of GitLab release links. Channels are
   configured post-import.
4. **Historical change requests (best effort):** import closed/merged PRs/MRs
   as metadata records only when the commit relationship is representable; open
   PRs require fetching head commits/branches and should be opt-in. Do not import
   approvals. Import conversation and inline comments where anchors resolve;
   report unresolved threads and squash/rebase merges explicitly. This phase needs
   a product decision on whether a lossy historical change record is more useful
   than linking to a saved source archive.
5. **Bitbucket Cloud** code mirror first, then issues/PRs based on demand.

## Open questions for implementation

- **Authorship policy:** explicit identity mapping for real accounts, import bot
  fallback, or both? (Recommendation: both, with a required mapping file for
  maintainers/assignees; never invent Vole accounts, and do not store provenance
  in the bio.) If per-user historical accounts are wanted later, that is a
  separate identity feature with an unclaimed status, structured origin fields,
  and a claim flow.
- **Provenance storage:** propose one optional `import` map
  (`provider`/`url`/`author`) on issues, change requests, and comments rather
  than top-level keys or a user-editable bio; the local journal still holds the
  source-to-ULID mapping and resume state. Exact field names, nested-value
  validation, and the rollout before older binaries can read `import` remain to
  be settled. If the format change is deferred, a body blockquote is the
  fallback.
- **Bulk write path:** build the whole metadata tree and push it in one or a few
  commits via the `metadata` packages/formats (fast, legal for maintainers), or
  emit one commit per entity through the CLI (slow, huge history, more faithful
  audit timing)? (Recommendation: batched tree write with dry-run validation,
  and clear docs that Vole's audit history records the import operator.)
- **Historical merged requests:** support squash/rebase PRs as closed/lossy
  records, or refuse them with an explanation? (Recommendation: refuse to call
  them Vole-merged; import as closed with a note if the user opts in.)
- **Default-branch operation:** the pending `vole admin repo edit` command adds
  this alongside description and visibility; the importer needs it (or the web
  settings page) to finish a new repository.
- **Limits behavior:** preflight and refuse a project over Vole's metadata limits
  by default, with an option to import only code or a filtered subset; never
  silently truncate.
- **Mapping journal and reference rewriting:** choose the journal location and
  format (file or SQLite), locking for concurrent runs, and the policy for
  unresolved, cross-repo, or non-imported references. It must persist source IDs
  to ULIDs/number rewrites for the run and audit without ever storing tokens.
  Re-running an import means a new repository and a new journal, not resuming
  over an existing one.
- **Reserved branch handling:** new repositories remove ordinary branch/tag
  collisions, but source branches named `vole` and `paca` collide with Vole's
  metadata and artifacts branches. Decide whether to refuse the source in
  preflight (simplest) or offer an explicit rename mapping.
- **Server-enforced quotas and chunking:** configured limits (`repo_max_refs`,
  `repo_max_metadata_entries`, `repo_max_metadata_bytes`, `repo_max_bytes`,
  `repo_max_lfs_bytes`, `max_blob_bytes`, `receive_max_bytes`) are not visible to
  the client through the normal metadata paths. Decide how a dry run discovers
  or states them, how large imports chunk pushes, and what to do with a source
  blob above `max_blob_bytes` (raising the limit vs converting to LFS, which
  rewrites history and commit SHAs).
- **Workflow and automation side effects:** metadata pushes and copied branches
  can trigger `push`, `issue`, `comment`, and `change-request` workflows, and
  rewritten mentions can satisfy `mentioned`/`replied-to` filters. Decide whether
  imports must run before workflows are configured/targeted, or whether the
  importer documents that these events will fire; the push boundary has no
  suppression switch today.
- **Confidentiality and privacy:** GitLab confidential issues and private
  project metadata have no Vole equivalent. Decide whether to skip, redact, or
  require a private target repository, and ensure visibility/ACL ordering cannot
  expose imported private content mid-import.
- **Identity edge cases:** define mappings for deleted/ghost users, provider bots
  and apps, renamed accounts, and display names that collide after
  normalization, plus how the operator's mapping file expresses explicit drops.
- **Transform failure policy:** say whether an unreadable attachment, head/blob
  fetch failure, over-limit body/title, missing commit, or unresolvable anchor
  fails the whole import, skips one entity with a report, or writes a lossy
  fallback. Preflight failures should be distinguishable from retryable network
  failures.
- **Release tag fidelity:** converting a lightweight tag to an annotated tag for
  release notes changes the tag object SHA, and signing is not preserved. Decide
  whether preserving exact tag objects or carrying release notes wins, and how
  GitLab link-only assets or partial asset downloads are reported.
- **Git object fidelity:** check submodules (and private relative URLs), missing
  or incomplete LFS objects, signed commits/tags, notes/pseudo-refs, and SHA-256
  repositories before copying refs; decide what is refused vs copied inertly.
- **Provider APIs and transport:** verify exact versions/endpoints/queries,
  token types and scopes, self-hosted base URLs, custom CAs/proxies, Git/LFS
  fetch credentials, and rate-limit/backoff behavior for GitHub Enterprise,
  GitLab self-managed, Forgejo/Gitea version variants, and Bitbucket Cloud/Data
  Center. Keep tokens out of argv, remotes, journals, logs, and commits.
- **Operator permissions:** new-repository-only imports need repository creation
  and final settings plus the content push. Decide whether one invocation uses
  an instance-admin credential for all of it, or whether an admin pre-creates an
  empty repository and finalizes settings around a maintainer-push import.

Prototype validation after the spike: add a small mapping package per provider
with golden fixture tests (no network), then run a dry-run against one real
repository from each of GitHub, GitLab, and Forgejo to measure API pagination,
rate limits, and metadata size before implementing the write path.
