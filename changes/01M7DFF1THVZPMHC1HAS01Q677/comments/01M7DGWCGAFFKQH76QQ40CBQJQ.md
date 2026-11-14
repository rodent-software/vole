---
author: keenan
created: 2026-11-14T17:15:03Z
reply_to: ""
---
Reworked on the branch before merge: channels are now server-side source state in
`data/channels.db`, not metadata on the `vole` branch and not a table in the
derived index.

- The CLI uses a new `vole-channel` SSH verb. `set`/`clear` require maintain,
  `list` requires read, and the target must be an annotated tag. Moves are
  audited as `channel.set` / `channel.clear`.
- The web channel page, the channel tree route, and release badges read the
  store directly.
- Removed the metadata-branch channel parser/validator, the index-derived
  `release_channels` table, and the hook path rules.
- `docs/reference/configuration.md` and `docs/operations.md` now list
  `data/channels.db` as authoritative and include it in backups.

The prose above predates this change. Verify run `01M7DGMS7RFFP3HNHFBXBR61PX`
succeeded on `262e516e`.
