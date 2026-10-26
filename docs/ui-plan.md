# UI plan

Working notes for Vole's web surface. Decisions here are the brief; change them
deliberately rather than by drift.

## Direction

- **Compact, not sparse.** Take Linear's information density and restraint.
  Avoid GitHub's whitespace-heavy chrome; avoid Sourcehut's bareness. A row of
  data should be readable at a glance, and a page should fit on one screen when
  it can.
- **Dark by default.** Every colour comes from a custom property on `:root`.
  A light theme is a second block of variables, not a rewrite; it currently
  follows the operating system's `prefers-color-scheme`.
- **Server rendered.** Go `html/template` produces the page. HTMX is the default
  dynamic layer, vendored into the binary; JavaScript remains for passkeys,
  clipboard copy, and rich widgets such as the label/assignee token input.
  No SPA, no client-side router, no npm build.
- **Progressive enhancement.** Forms keep a normal `method`/`action` fallback.
  Handlers answer a fragment when `HX-Request: true` and a redirect otherwise.
- **Identity later.** Keep the `vole` wordmark as a placeholder and keep colour,
  type, radius, and spacing in tokens so a real identity is a token swap.
- **Single tenant.** No organisation/workspace switcher. The global bar has one
  public destination, plus the account menu; the repository owns its own
  horizontal tabs.

## Navigation model

Global bar (slim): `vole` · `Activity` · search · account menu. The wordmark is
home, so there is no separate Repositories link. The account menu carries
Account, Status for instance admins, and Sign out; the current destination is
marked. Search is a field on wide screens and takes its own row on narrow ones.

Repository header: the repository name and its short description sit above the
tabs at the home-page header scale, with a lock for a private repository or a
globe for a public one. The tab's own header is a smaller section title because
the tabs, not the page, are the navigation. The tabs are:

`Overview` · `Activity` · `Code` · `Issues` · `Change requests` · `Releases` · `Runs` · `Locks` · `Settings`

No sidebar. A sidebar only pays for its width when there are many persistent
destinations; here the repository has several and the global bar has one, and
they fit on one row at desktop widths. On narrow screens the tab row scrolls
horizontally rather than collapsing into a menu.

Every tab opens with the same page header: a title and one-line summary on the
left, and that tab's actions (or branch picker) grouped on the right. Filters and
list controls stay below the header; the header is the only place a tab's primary
action lives.

The repository tab opens Overview: README in the main column; recent commits,
recent runs, releases, contributors, languages, and size in the sidebar. Activity is the
chronological feed: issues, change requests, comments, and releases with type filters. Code is an editor-style browser: a persistent tree on the left and the
open file in the large right-hand pane; file and folder links swap only that pane
through HTMX. Markdown opens as source; a Source/Preview toggle renders it at full
pane width. The branch crumb returns to the Code overview rather than opening a
second directory listing. Settings appears for the viewer when the repository
ACL gives them the admin role.

## Surfaces

Status: `done` exists today · `wip` in progress · `todo` missing.

### Global

- done — repository list (`/`)
- done — sign-in, registration, enrollment link
- done — account (name, keys, passkeys, sessions)
- done — styled 404 page everywhere, including missing detail resources and
  download paths
- done — styled 500 page everywhere; a handler panic before the first byte is
  recovered into it, and the detail is logged rather than rendered
- done — search across visible repositories, by name and description, from the
  chrome on every page
- done — landing page at `/`: instance identity, repository cards with top
  language, last commit, issue/change-request counts, and latest release, with a short
  activity rail beside them
- done — instance-wide activity feed at `/activity`, merged from every
  repository the viewer can read, with the repository named on each event, a
  type filter, and 50-event pages
- done — instance admin: repository creation and access rules, accounts,
  enrollment links, admin grants, keys, and sessions
- done — instance-admin status page at `/status` with storage and filesystem
  usage, LFS/log/artifact breakdowns, page-view and unique-user counts, runner
  presence and queue depth, and an effective configuration summary. The page is
  split into Overview, Storage, Runners, and Configuration tabs; `/healthz` stays
  the plain-text probe and old `/runners` links redirect to the Runners tab.

### Repository

- done — code browser: persistent file tree, HTMX file/folder swaps, blob with
  line numbers, raw, markdown source with an explicit full-width preview
- done — commit history, commit view, parent links, diff
- done — issues list/detail, comments, filters, close/reopen, labels and assignees (create and edit)
- done — change-request list/detail with Conversation, Files and Runs tabs; one-level threaded discussion UI, approvals, file tree and diff, inline review comments, close/reopen
- done — releases list/detail, artifacts, archives
- done — locks
- done — run detail, log, artifacts
- done — runs list per repository (`/r/{name}/runs`) with status filters
- done — repository activity feed on `/r/{name}/activity`: issues, change requests,
  comments, releases, type filters, and HTMX fragment updates
- done — activity events from metadata-log state changes (closed/reopened),
  actor filter, and assignee filter
- done — repository settings: description, default branch, visibility
- done — danger zone: rename and delete with typed confirmation
- done — compare view (`/r/{name}/compare/{base}...{head}`), with three-dot
  merge-base or two-dot endpoint semantics, commit list, and diff
- done — file history and blame, with links from the blob toolbar
- done — language-aware file icons in the code tree, directory list, and file
  search results
- done — code search within a repository: file names and plain-text contents at
  a chosen branch, with line anchors
- done — release create/edit from the browser: annotated tags with notes;
  notes editable until files are attached
- done — inline review comments render beneath the diff line; the composer opens
  in place and a posted comment returns to its line note. Conversation comments
  carry a collapsed excerpt from the blob they anchored to

### CI

- done — runner list, queue, run detail/log/artifacts
- done — contributor-branch CI approval on the change request, not the Runs tab or code browser
- done — workflow/job list per repository at `/r/{name}/workflows`: triggers,
  jobs, runner labels, image, steps, outputs, and the latest run for each job
- done — cancel a queued run and rerun a finished one as another attempt; a
  running job is not interrupted

## Slice order

1. ~~**Foundations**~~ — embedded template files, tokenised CSS, slim shell,
   repository tabs, styled 404 and 500.
2. **Code browsing** — done: overview/code split, stats, contributors, runs
   list, editor-style tree, HTMX navigation, line-numbered blobs, commit/diff,
   syntax highlighting.
3. **Issues and change requests** — done: list/detail layout, composer, filters,
   close/reopen, discussion, label/assignee triage, writing inline review
   comments.
4. **Activity and settings** — done: repository activity feed with state
   change requests and actor/assignee filters, repository settings (description, default
   branch, visibility, danger zone), and the instance-admin access section on the
   same Settings page.
5. **Instance admin** — done: repository create at `/repos/new`, access rules on
   each repository's Settings tab, rename/delete for repository admins, and
   `/users` for accounts, enrollment links, admin grants, retirement, keys, and
   sessions.
6. **CI** — done: workflow/job list, cancel a queued run, rerun a finished
   one as another attempt.
7. **Polish** — done: repository search, code search, issue/change-request pagination,
   empty states, a light token block, skip link, focus-visible outlines, and
   narrow-screen table handling. Remaining: a deliberate responsive and
   accessibility audit at 1440/1024/390 px with a real browser.

## Dynamic layer

HTMX 2.0.11 is pinned at `server/web/static/htmx.min.js` (Zero-Clause BSD,
license beside it). It is served from the embedded static assets and loaded on
every page. Interactions are converted one flow at a time:

- done — issue close/reopen, labels, assignees, and comments update their
  section in place. Labels and assignees save on token change; there is no
  visible save button.
- done — change approval updates the sidebar, comments update the discussion
  fragment, and close/reopen are page actions.
- done — Issues and Change requests filters swap their list fragment and push the URL.
- done — repository activity feed swaps its event fragment for type filters and
  pushes the URL.
- done — diff lines open an anchored composer in place; posted anchors are
  stored with the reviewed blob and returned to beneath the line.
- done — the Files tab swaps only the selected file's diff pane from its tree,
  and pushes the file URL.
- done — the Runs tab lists the head commit's workflow results and links to each
  run.

The token input and passkey ceremonies stay custom JavaScript: HTMX moves HTML
from the server, it does not manage client-side chip state or credential APIs.

## Activity feed

No notification table and no per-account inbox. The feed is derived from Git, the
metadata branch, tags, and the run queue. Events carry a type, time, actor,
title, link, and (for issue/change-request events) assignees, so the same feed can be
filtered by actor and assignee.

Repository feed is done on `/r/{name}/activity`; Overview stays the repository
summary. The instance feed is `/activity`, over visible repositories, with the
repository named on each event, a type filter, and 50-event pages. The landing
page shows the ten most recent events as a rail beside the repository grid,
because a forge's front door should show its repositories first. State changes such as closed and reopened
come from the metadata branch log, which carries a canonical
`issue: <id> <state>` and `request: <id> <state>` subject. The feed covers
issues, change requests, comments, approvals, state changes, and releases. Commits and
CI runs are not events: the overview and the runs tab already show them.

## Admin scope

Instance admin covers the operations that used to be CLI-only:

- accounts: create with an enrollment link, retire, grant/revoke admin;
  inspect/revoke keys and sessions
- repositories: create, rename, delete
- per-repository ACL: set roles, default role, approvals, checks, runners

The Accounts page will not ask an admin to paste an account's SSH key. Account
creation uses the existing `identity.CreateWithInvite` path and returns a
one-time enrollment link; browser sign-in must be enabled for that link to work.

Repository admins still own repository settings (description, default branch,
visibility, danger zone). Instance admins see an additional access section on the
same Settings page: roles, the default role, approvals, checks, and runners.
Repository creation stays an instance-admin operation, but it is a standalone
page reached from the home page rather than a repository-list admin screen.

Accounts live at `/users`, reached from an Accounts item in the top navigation
that is shown only to instance admins. Every admin write uses the existing stores,
CSRF, and the audit log; the web is a second surface over the same operations,
not a second implementation.

## Icons

Icons are Lucide 0.468.0 SVGs (ISC, license at `server/web/static/lucide.LICENSE`),
stored as path data in `server/web/icons.go` and rendered inline with
`{{icon "name"}}`. No icon font, no CDN, no network request; they inherit
`currentColor` and size with the surrounding text. A test checks that every icon
named in a template exists.

## Rules

- Every state-changing form carries the CSRF hidden input.
- A private repository answers 404, never 403.
- No inline CSS or JS in templates; assets live in `server/web/static/`.
- Tables are for tabular data; navigation and page chrome are not tables.
- Test the page at 1440, 1024, and 390 px wide before calling it done.
