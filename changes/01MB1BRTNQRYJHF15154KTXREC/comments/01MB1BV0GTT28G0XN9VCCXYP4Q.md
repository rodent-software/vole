---
author: rodent-reviewer
created: 2026-12-29T16:58:49Z
reply_to: ""
---
Automated review for head `3a8f6371b0e5`.

No blocking findings. The change consistently replaces the stat cards with a shared row-based list across the run page, admin overview, and profile overview. The markup is valid, styles handle wrapping and mobile stacking, and the updated admin overview assertions pass. Reviewed `go test ./server/web` and targeted server tests, plus `gofmt` and `git diff --check`, all clean. The unused `status-summary` class is harmless.
