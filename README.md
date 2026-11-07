# Vole

**A forge that lives in your Git repo.**

Vole keeps a project's work beside its code. Issues, comments, change requests,
reviews, and releases are stored in Git, so a clone carries all of it. CI history
stays on your own instance.

## Why Vole

- **An outage does not stop you.** Nothing sits in a vendor's database, so a clone
  with the code is a copy of the work.
- **CI runs where you put it.** Start a runner anywhere with Docker, Podman, or
  nerdctl and Vole sends it work over SSH. A spare desktop is a build machine.
- **One binary, one config file.** No database server, no message queue, and no
  proxy: Vole obtains its own TLS certificates. No cloud account needed.
- **Sign in without passwords.** People who file issues enroll a passkey from a
  one-time link, so there is no password database to protect.
- **Small on purpose.** Fewer moving parts, and a codebase you can read end to
  end.

Vole is deliberately smaller than GitHub or GitLab. If you need a wide feature
matrix or enterprise controls, another forge will serve you better.

## Learn more

- [Documentation](docs/README.md): build it, deploy it, and look up a command.
- [Contributing](CONTRIBUTING.md): the issue and change-request workflow.
- [Development](DEVELOPMENT.md): tests, the checks CI runs, and using Vole as a
  Go library.
- [License](LICENSE): Apache 2.0. Third-party notices are in [NOTICE](NOTICE).
