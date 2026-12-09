---
author: keenan
created: 2026-12-09T16:58:37Z
reply_to: ""
---
Verify is green on the new runner: run 01M9DVCY2P2PKM7Z2W69RGXDE0, `success` in 7m 6s, `counts: yes`, guest `linux/amd64` on `ci-runner-1`. The runner service is live on `keenan-pc` (dedicated `ci-runner` account, Paca Linux assets, `--guest linux/amd64 --repos vole`), and the old DigitalOcean runner key was revoked.

The live instance is on 67fe2b2; its three columns were added manually to restore service. This request's version bump is what makes the next upgrade run the migration itself.
