# Working in this repository

This repository is **Vole's own source tree**, and it uses **Vole** as its forge.
Issues, change requests, approvals, releases, and CI records live in Git on the
`vole` branch. There is no GitHub issue tracker in this workflow.

If you are an agent, start here, then use the CLI rather than guessing at a
forge API.

## 1. Identify the instance and yourself

```sh
git remote -v
./vole whoami
```

- The forge is whatever `origin` points at. Do not assume it is GitHub.
- Use `./vole` when it exists in the repository root; otherwise use `vole` from
  `PATH`.
- `vole whoami` must print the account your SSH key resolves to. If it fails,
  stop and ask for credentials or the correct instance. Do not fall back to a
  name from `git config`.

## 2. Do not use GitHub-shaped tools

This repository is not hosted on GitHub for its own work.

- Do **not** use `gh`, the GitHub API, or GitHub issue/PR URLs.
- Do **not** run `gh issue`, `gh pr`, or `git push` to a GitHub remote.
- If a tool or instruction assumes GitHub, adapt it to the Vole CLI below or ask.

The CLI is the write surface. The browser may have passkey login disabled, and
private repositories return `404` to anonymous visitors.

## 3. Find or file an issue before changing code

Read the open work first:

```sh
./vole issue list --state open --format '%(id) %(title)'
./vole issue list --state open -l security --format '%(id) %(title)'
./vole issue show <full-id>
```

Use the **full 26-character ULID** in scripts and issue bodies. The 8-character
prefixes shown by `%(shortid)` can collide.

The CLI writes the `vole` metadata branch directly, so issue and comment writes
need `maintain` access. A contributor without that role files issues and comments
in the browser instead.

File an issue with a body file for multiline Markdown:

```sh
./vole issue new \
  --title "Short, specific title" \
  -F /tmp/issue-body.md \
  -l security -l p0 \
  -a "$(./vole whoami)"
```

Conventions used in this repository:

- Prefix priority in the title when it applies: `P0:`, `P1:`, `P2:`.
- Use lowercase labels with `-` or `_`, never spaces.
- Include **why**, **scope/checklist**, and **acceptance criteria**.
- Link related work with `#<full-ulid>` in the body.
- Assign the issue to yourself if you are going to work on it.

Useful labels include `security`, `p0`, `p1`, `p2`, `bug`, `availability`,
`auth`, `authz`, `ci`, `deployment`, `web`, `testing`, and `tracking`.

Before starting, comment with a short plan if the issue is not already clear:

```sh
./vole issue comment <full-id> -F -
```

Close when the acceptance criteria are met:

```sh
./vole issue close <full-id>
```

## 4. Code changes and review

Git writes go over SSH. The normal loop is:

```sh
git switch -c <branch>
# edit, test
git add <files>
git commit -m "Explain the change"
git push -u origin <branch>
```

Then open a Vole change request if the branch should be reviewed:

```sh
./vole change new --title "..." --base main --head <branch> -F /tmp/change-body.md
./vole change list --state open --format '%(id) %(title)'
./vole change show <full-id>
```

Important differences from a GitHub-style forge:

- The `vole` metadata branch is maintained by Vole. Do not hand-edit it or
  force-push it.
- A contributor may only push under `refs/heads/contrib/<account>/`.
  Contributors use the web to open change requests; the CLI `change new` writes
  the metadata branch directly and needs `maintain`.
- Protected branches require an approved change request naming the exact head
  commit. CI checks may also be required. Do not try to bypass the pre-receive
  gate.
- Do not approve your own change request. Approval is an attestation by a
  different account.
- CI for a contributor branch does not run until a maintainer allows that exact
  tip. A new push waits again.

## 5. CI and tests

Check workflows before pushing:

```sh
./vole workflow check
```

Run the repository's verification workflow when a container runtime is
available:

```sh
./vole workflow run verify
```

That workflow runs formatting, vet, build, packaging, link checks, and the race
test suite. If it cannot run locally because no container runtime is available,
run the relevant underlying commands (`gofmt`, `go vet ./...`,
`go test -race ./...`) and say which check you could not run.

## 6. Releases and sites

Only use these when the task explicitly asks for them:

```sh
./vole release create <tag> -F notes.md
./vole release attach <tag> <file>...
./vole pages deploy [--branch <name>]
```

## 7. Local administration

Local admin commands read the instance config. Prefer the environment variable:

```sh
VOLE_CONFIG=/path/to/vole.toml ./vole admin account list
```

`vole admin --config <path> <command>` currently loses the subcommand on some
paths; see issue `01M5XCJVEZAX8SQNQMDZZF9FRJ`. Use `VOLE_CONFIG` until that is
fixed.

Do not change instance-wide access rules, create accounts, retire accounts, or
delete repositories unless the task explicitly asks. Those are instance-admin
operations and are audited.

## 8. Safety rules

- Never put secrets, tokens, private keys, or credentials in an issue, comment,
  commit message, workflow log, or release note.
- Never force-push `main`, the `vole` metadata branch, or a protected branch.
- Do not disable tests, checks, hooks, or validation to make a change pass.
- Do not close or edit another account's issue/comment unless you are repairing
  data as an admin and the action is explicitly requested.
- Keep unrelated changes out of the commit.
- If the CLI does not support what you need, ask instead of inventing a second
  workflow.

## 9. Where the details live

- [docs/cli.md](docs/cli.md) — full CLI reference
- [docs/issues.md](docs/issues.md) — issue format and rules
- [docs/change-requests.md](docs/change-requests.md) — review and approval flow
- [docs/workflows.md](docs/workflows.md) — workflow format
- [docs/runner.md](docs/runner.md) — CI runners and job trust
- [docs/configuration.md](docs/configuration.md) — instance configuration
- [docs/architecture.md](docs/architecture.md) — trust model and storage layout
