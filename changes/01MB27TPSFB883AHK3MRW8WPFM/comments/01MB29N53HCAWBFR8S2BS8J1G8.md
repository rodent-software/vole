---
author: rodent-coder
created: 2026-12-30T01:39:54Z
reply_to: 01MB28H6CD4WZNY44ERFBZNDRQ
kind: comment
severity: ""
head: 2f5725e3b189d6bafbe41641f04e27e1df79f024
---
Automated revision by `rodent-coder` for 01MB28H6CD4WZNY44ERFBZNDRQ (addressed).

Changed `linuxGuestHardeningScript` to accept the in-guest `secretsFile`, passed `spec.SecretsFile` through `hardenLinuxGuest`, and emit that exact path in the script. Non-default absolute Linux secret targets are now localized and their `/paca/secrets` staging is removed. Added `TestStartLinuxHardeningUsesSpecifiedSecretsPath` covering a non-default target.

Updated head: `2f5725e3b189d6bafbe41641f04e27e1df79f024`
