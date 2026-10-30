# UI plan

Working notes for Vole's web surface. Decisions here are the brief; change them
deliberately rather than by drift.

## Direction

- **Compact, not sparse.** Take Linear's information density and restraint.
  Avoid GitHub's whitespace-heavy chrome; avoid Sourcehut's bareness. A row of
  data should be readable at a glance, and a page should fit on one screen when
  it can.
- **Everforest is the theme.** Every colour comes from a custom property on
  `:root`; `static/everforest.css` supplies six variants over the same layout:
  dark and light, each in hard, medium, and soft contrast. The picker lives on
  the Account page, and `static/theme.js` applies the saved variant before the
  first paint. Its `System` default follows the operating system's dark or
  light preference and uses the medium contrast; the base sheet's tokens remain
  the fallback.
- **Readability first.** Lexend is the UI face and JetBrains Mono is the code
  face; both are self-hosted WOFF2 under `static/fonts/` under the SIL Open Font
  License 1.1, with the system stacks as fallback. The medium (100%) base is
  15.4px with a 1.55 line height and subpixel-friendly smoothing. Every explicit
  font size is multiplied by `--font-scale`; the Account page's Text size presets
  are 90%, 100%, and 110%, stored in this browser and applied before first paint.
  Medium is the default and matches the former Large size.
- **Server rendered.** Go `html/template` produces the page. HTMX is the default
  dynamic layer, vendored into the binary; JavaScript is required — passkeys,
  clipboard copy, and rich widgets such as the label/assignee token input all
  need it. No SPA, no client-side router, no npm build.
- **JavaScript required.** There is no no-script fallback: a browser without
  JavaScript gets a page it cannot operate. Forms post through HTMX, and handlers
  answer a fragment when `HX-Request: true` and a redirect otherwise.
- **Identity later.** Keep the `vole` wordmark as a placeholder and keep colour,
  type, radius, and spacing in tokens so a real identity is a token swap.
- **Single tenant.** No organisation/workspace switcher. The global bar is
  limited to Home, Activity, search, and the account menu; the repository owns
  its own horizontal tabs.

## Navigation model

Global bar (slim): `vole` · `Home` · `Activity` · search · account menu. The
wordmark links home too, but the text destination keeps the mark from being the
only label. The account menu carries Account, Status for instance admins, and
Sign out; the current destination is marked. Search is a field on wide screens
and takes its own row on narrow ones.

Repository header: the repository name and its short description sit above the
tabs at the home-page header scale, with a lock for a private repository or a
globe for a public one. Repository-level actions sit at the right of that name
line: Clone always, and Site only when the repository has a deployed site. The
tab's own header is a smaller section title because the tabs, not the page, are
the navigation. The tabs are:

`Overview` · `Activity` · `Code` · `Issues` · `Changes` · `Releases` · `Runs` · `Locks` · `Settings`

No sidebar. A sidebar only pays for its width when there are many persistent
destinations; here the repository has several and the global bar is separate,
and they fit on one row at desktop widths. On narrow screens the tab row scrolls
horizontally rather than collapsing into a menu.

Every tab opens with the same page header: a title and one-line summary on the
left, and that tab's actions (or branch picker) grouped on the right. Filters and
list controls stay below the header; the header is the only place a tab's primary
action lives.

The repository tab opens Overview: README in the main column; recent commits, open
issues and change requests, recent runs, releases, contributors, and languages in the
sidebar. Activity is the chronological feed: issues, change requests, comments, and
releases with type filters. Code is an editor-style browser: a persistent tree on the left and the
open file in the large right-hand pane; file and folder links swap only that pane
through HTMX. Markdown opens as source; a Source/Preview toggle renders it at full
pane width. The branch crumb returns to the Code overview rather than opening a
second directory listing. Settings appears for the viewer when the repository
ACL gives them the admin role.

A blob is served as escaped lines with their numbers and `id="L<n>"` anchors, and
the browser colours it: `static/prism-worker.js` holds Prism and every language it
ships, so the server names the language (an extension table, not a detector) and
does no lexing. The worker starts only on a page with a blob; a file the table
does not claim is served plain.

## Surfaces

Status: `done` exists today · `wip` in progress · `todo` missing.

### Global

- done — repository list (`/`)
- done — sign-in, registration, enrollment link
- done — account (name, theme, text size, keys, passkeys, sessions)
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
  usage, LFS/artifact breakdowns, page-view and unique-user counts, runner
  presence and queue depth, and an effective configuration summary. The page is
  split into Overview, Storage, Runners, and Configuration tabs; `/healthz` stays
  the plain-text probe and old `/runners` links redirect to the Runners tab.

### Repository

- done — code browser: persistent file tree, HTMX file/folder swaps, blob with
  line numbers, raw, markdown source with an explicit full-width preview
- done — a README's relative links and images resolve against the document's own
  directory and open on the code surface, so the same README works from the
  overview and from the code browser
- done — commit history, commit view, parent links, and a diff per changed file
  in the same file-tree-and-pane layout as a change's Files tab
- done — issues list/detail, comments, filters, close/reopen, labels and assignees (create and edit)
- done — change-request list/detail with Conversation, Files and Runs tabs; one-level threaded discussion UI, approvals, file tree and diff, inline review comments, close/reopen, and linked issues in an Issues section with a search picker and unlink control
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
- done — change approval updates the live status regions and the page actions,
  comments update the discussion fragment, and close/reopen are page actions.
- done — the change page polls one live endpoint that returns out-of-band
  updates for the status regions; the target picker, issue search, and
  discussion are outside that swap.
- done — the change Issues section links and unlinks issues in place.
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

### Dynamic regions

Every dynamic area is one of two kinds. A **state region** holds a form, input,
open popover, or editor and is replaced only by the action that owns it. A
**live region** is read-only status or data and may be refreshed in the
background. A poll response may contain live regions only; if a widget needs
both, its data child is a separate live region and its controls are left alone.

The change sidebar follows this split. `GET /r/{name}/requests/{id}/live`
returns `request-review-status`, `request-changes`, `request-approvals`,
`request-checks`, `request-combined`, and `request-merge-note` with
`hx-swap-oob="outerHTML"`. The poll element itself uses `hx-swap="none"`, so the
target picker, issue search, and comment composers keep their state while the
status updates. Write responses use the same out-of-band group when they change
more than one live region, or target one state region directly when the write
belongs to that widget. The page action group is updated by writes, not by the
poll, so a poll never replaces a form. The live handler runs the status loader
only; linked issues, numbering, and branch-picker options are loaded by the full
sidebar and the writes that own those state regions. Trigger conditions are for
visibility and throttling, not for pausing a poll because a widget happens to be
open.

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

## Where the code lives

`server/web` is the whole HTML surface. It is one package, split by what a file
answers rather than by layer:

| File | Holds |
|---|---|
| `web.go` | the `Web` type, `New`, `render`, `open`, the error pages, `htmxRequest` |
| `page.go` | `Page`, `pageSection`, `who`, `nav` — the data every page and fragment starts from |
| `templatefuncs.go` | the template function map, with a note on escaping (`esc` vs `pathurl`) |
| `ui.go` | relative time, avatar initials and tone, breadcrumbs, `safePath`, the `pager` |
| `markdown.go` | the goldmark + bluemonday boundary, `#42` / `#<ulid>` cross-references, and resolving a tree document's relative links against its own directory |
| `auth.go`, `auth_handlers.go` | passkeys, sessions, CSRF, the middleware, the sign-in pages |
| `templates.go`, `icons.go`, `file_icons.go` | embedding, the icon set, language classes |
| `templates/` | one file per destination; `chrome.html`, `components.html`, `diff.html` and `role-picker.html` hold what two surfaces share |
| `home.go`, `activity.go` | the landing page and the two activity feeds |
| `overview.go`, `codebrowser.go`, `code_tree.go`, `code_search.go`, `commit.go`, `compare.go`, `diff.go`, `file_history.go`, `highlight.go` | one code-side read surface each |
| `issues.go`, `requests.go`, `request_view.go` | the issue pages, the change-request list and new form, the change conversation page |
| `request_files.go` | a change's Files tab and its inline review comments |
| `releases.go`, `runs.go`, `workflows.go`, `locks.go` | release, run, workflow and lock pages |
| `comments.go` | the comment view, the thread builder, the action menus, the snippet |
| `comment_writes.go` | add, edit and delete a comment, for both surfaces |
| `tokens.go`, `rolepicker.go` | the label/assignee token input and the instance/repository role control |
| `write_context.go`, `capabilities.go`, `audit.go` | the write gate, the ACL rules a page and a handler share, the audit log |
| `writes.go`, `release_actions.go`, `run_actions.go`, `ci.go`, `account.go` | the browser's writes, by what they change |
| `settings.go`, `admin_access.go` | repository settings, and the instance-admin access rules on the same page |
| `admin.go`, `admin_repos.go`, `admin_users.go`, `status.go`, `runners.go` | the instance-admin gate, accounts, repository creation, status, runners |

Read handler files answer a page or an HTMX fragment; `*_actions` and `writes.go`
answer a form POST and redirect. A handler resolves the repository through
`w.open`, which is also what makes a private repository indistinguishable from a
missing one, and builds its data with `w.page` so the chrome always agrees with
the ACL.

Every write starts at `beginWrite`, which establishes the session, the body bound,
the CSRF token, the repository and its rules, and parses the form in that order —
`beginPost` and `beginAdminPost` are the account-scoped and instance-admin
equivalents. The handler then asks `capabilities.go` for the one rule it needs
(`canDiscuss`, `canOpenChangeRequest`, `canTriage`, `canApprove`, `canMaintain`,
`canModerateComment`), which is the same function the page used to decide whether
to draw the control. A rejected write answers through `w.refuse`, a 403 that never
re-renders; a write that fails for another reason answers through `w.fail`, which
re-renders the section with the message for HTMX and returns the message as text
otherwise.

A comment is the same object on an issue and on a change request:
`metadata.Comment` is one type for both, so `comments.go` has one view, one thread
builder and one set of action rules, and `comment_writes.go` has one
implementation each of add, edit and delete. A `commentTopic` names what the two
surfaces do differently — which writer runs, which section re-renders, where a
plain form post lands — and a change request adds the one thing an issue cannot
have: a comment anchored to a line of the diff, with a snippet of the lines it was
written about.

Templates live under `server/web/templates/`, one file per destination, with a
page's fragments in the page's own file so a fragment and the element it swaps
are read together. Four files hold what more than one surface uses: `chrome.html`
(shell, global bar, repository header, error page), `components.html` (token
input, commit list, file tree, pager), `diff.html`, and `role-picker.html`. All
templates share one namespace, so a fragment name is prefixed with its surface
(`issue_labels`, `code_main`, `review_main`, `commit_main`); a fragment both
surfaces render keeps the shared name (`comment_thread`, `comment_card`).

The file tree is one widget for all three browsers. The code browser, a change's
Files tab and a commit page pass the same tree nodes through `treeContext` or
`commitTreeContext`, and `treeView.Href` decides whether a row opens a blob at a
ref, the file's diff in a change, or the file's diff in a commit. A commit is the
same shape as the Files tab because it answers the same question one file at a
time: the tree is built from `git show --name-status`, a single row's patch is
read on demand, and only the pane is swapped when a row is opened. The pager is
likewise one control for issues, change requests, and the instance feed: the
handler supplies the URLs, the label, and (for HTMX) the fragment to swap.

Static assets are served from `/static/` and embedded in the binary at build
time; nothing is loaded from a CDN and no template inlines CSS or JS. The passkey
script is an ordinary asset (`static/auth.js`) and runs under the same CSP as the
rest: `script-src 'self'`.

One asset is fetched on demand. Landing a change request redirects to the request
page with `?merged=1`, and `static/app.js` answers that parameter by loading
`static/confetti.browser.js` (canvas-confetti 1.9.3, ISC, license at
`server/web/static/canvas-confetti.LICENSE`) and firing a one-second version of
the library's "fireworks" volley from the left and right edges of the viewport.
Nothing bursts from the centre, so the celebration frames the page it lands on
instead of covering it. The parameter is
read once and removed from the address with `replaceState`, so a reload, a bookmark
or a shared link is an ordinary visit; the library honours
`prefers-reduced-motion` through `disableForReducedMotion`. Every other page pays
nothing for it, which is why the 25 KB bundle is acceptable where a
loaded-always library would not be.

The burst always comes from an instance created with `useWorker: false`. The
library's default export opts into a Web Worker built from a `blob:` URL, which
`default-src 'self'` blocks — and it transfers its canvas to that worker before
drawing, so the canvas appears and stays empty with no error. Drawing on the main
thread avoids the CSP question entirely instead of widening the policy with
`worker-src blob:` for a celebration.

The route table is `server/routes.go`, one function per surface (assets, global,
auth, admin, repository, git). Routes are grouped by prefix rather than by
registration order because `ServeMux` ranks by pattern specificity, and the
catch-all 404 is registered last only so a reader finds it there.

## Icons

Icons are Lucide 0.468.0 SVGs (ISC, license at `server/web/static/lucide.LICENSE`),
stored as path data in `server/web/icons.go` and rendered inline with
`{{icon "name"}}`. No icon font, no CDN, no network request; they inherit
`currentColor` and size with the surrounding text. A test checks that every icon
named in a template exists.

The header emblem is `static/vole-head.png` used as a CSS mask and tinted with the
theme's ink, so it follows the selected Everforest variant. The favicon is a
separate transparent mark: `favicon.svg` and the light/dark PNG fallbacks switch
between black and white from `prefers-color-scheme` (the browser window's mode),
not from the in-app theme choice. That keeps the tab icon legible against the
browser's own tab colour.

## Fonts

Lexend (UI) and JetBrains Mono (code) are self-hosted variable WOFF2 subsets under
`server/web/static/fonts/`, split into Latin and Latin-ext. Their OFL 1.1 license
texts sit beside them, and the system stacks in `--font`/`--mono` cover scripts
outside those ranges and the pre-load state. No CDN and no runtime font request
outside `/static/`.

## Rules

- Every state-changing form carries the CSRF hidden input.
- A write handler opens with `beginWrite` (or `beginPost`/`beginAdminPost`); it
  never reads the session, the CSRF token, the repo ACL, or the form by hand.
- A control and the handler that accepts it ask the same function in
  `capabilities.go`; neither restates the rule.
- A private repository answers 404, never 403.
- A rejected write answers through `refuse` (403) or `fail` (the section with the
  message for HTMX, plain text otherwise). A failed write is not a place for the
  styled error page: that page is for a 404 or a 500, where there is no form to
  return to.
- No inline CSS or JS in templates; assets live in `server/web/static/`.
- One file per destination under `templates/`, with the page's fragments beside
  it; anything two surfaces share goes in `chrome.html`, `components.html`,
  `diff.html` or its own component file.
- Stylesheet sections are listed in the table of contents at the top of
  `vole.css`; add a line there when a section is added or moved. The base sheet
  stays the authority; every Everforest rule in `everforest.css` must stay
  scoped to `[data-theme^="everforest-"]`.
- Tables are for tabular data; navigation and page chrome are not tables.
- Test the page at 1440, 1024, and 390 px wide before calling it done.
