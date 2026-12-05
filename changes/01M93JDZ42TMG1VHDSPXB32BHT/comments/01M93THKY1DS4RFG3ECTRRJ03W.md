---
author: keenan
created: 2026-12-05T19:22:55Z
reply_to: ""
---
Closing this as superseded by the Go port plan in Paca #50
(https://rodent.software/paca/n/50).

The Swift macOS parity stack is not being merged, and Vole should not depend on
Swift-only Paca flags just before cutover. The Go implementation will provide
this behaviour; the plan records it in Paca's `docs/port-to-go.md`. The branch
is retained for reference. Shell and platform handling for Windows guests will
be added to Vole as part of the Go port.
