---
author: keenan
created: 2026-11-08T20:30:59Z
reply_to: ""
---
Added six more palettes for variety:

- Rosé Pine Moon (dark)
- Rosé Pine Dawn (light)
- Kanagawa Wave (dark)
- Dracula (dark)
- Tokyo Night (dark)
- Ayu Light (light)

Each has a full token set including `--syn-*`, and the six ids are reserved in the instance-theme name check (`rose-pine-*`, `kanagawa-*`, `ayu-*`, exact `dracula` / `tokyo-night`). All five upstream projects are MIT; their notices and license files are in `NOTICE` and `server/web/static/`.

Head moved to `97b3b02`; `./vole workflow run verify` passes, including the license inventory.
