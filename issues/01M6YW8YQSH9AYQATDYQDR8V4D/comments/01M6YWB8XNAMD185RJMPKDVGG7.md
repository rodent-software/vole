---
author: keenan
created: 2026-11-09T00:46:48Z
reply_to: ""
---
Seen while setting up a runner on a fresh Ubuntu 24.04 machine. The three deployment failures that came out of that session are #237 (the packaged unit cannot run rootless podman), #239 (no unqualified-search-registries) and #241 (no systemd user manager for cgroups). The container that produced this failure was working by the time of the last attempt, so the report stands on its own.
