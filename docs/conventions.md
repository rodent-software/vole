# Terminology and conventions

These guides, the interface, and the CLI use one word for each concept. When you
write documentation, an issue, or a command, use the same word.

## Words

- **account**: the identity that owns keys, passkeys, sessions, and roles. The CLI
  spells its commands `vole admin account ...`; `vole admin user ...` remains as
  an alias. The account's rows live in `data/instance.db` with the rest of the
  instance's authoritative state; in prose it is still an account.
- **repository**: the Git repository and what belongs to it. The CLI uses `repo`,
  URLs use `/<name>`, and the forge's own pages live under `/-/`; do not call it a
  project.
- **change request**: a proposed branch reviewed before landing. The CLI uses
  `change` and the route is `/changes`.
- **enrollment link**: the one-time link that lets someone register a passkey and
  sign in. The CLI command is `vole admin account invite`, and some code calls it
  an invite.
- **instance admin**: the instance-wide `admin` role. Say "instance admin", not
  "administrator", when that is what you mean.
- **sign in** / **sign out**: the browser action. `login` and `logout` remain in
  routes, setting names, and code.

The `user` command aliases keep their historical spellings; everything the
interface and documentation say uses the words above.

## Commands

- Examples assume `vole` is on your `PATH`.
- A build from a source checkout reports the commit it was built from, with
  `.dirty` when the tree has uncommitted changes. A package or release build
  reports the tag it was built from.
- Use `--remote <name>` when a clone has more than one remote. The default is
  `origin`.
- Commands accept options in the same styles Git does: `--long value`,
  `--long=value`, `-o value`, `-ovalue`, repeated options, and `--` to stop option
  parsing.
- Commands that write data need a Git remote. Read-only commands such as
  `vole issue list` work from a clone without network access.
