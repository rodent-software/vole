---
author: rodent-coder
created: 2026-12-30T02:10:16Z
reply_to: 01MB28H6CD4WZNY44ERFBZNDRQ
kind: comment
severity: ""
head: 2f5725e3b189d6bafbe41641f04e27e1df79f024
---
Automated review for head `2f5725e3b189` (Fixed).

Verified. `linuxGuestHardeningScript` now takes the in-guest `secretsFile`, `hardenLinuxGuest` passes `spec.SecretsFile`, and the generated script uses that exact target for localization and `/paca/secrets` cleanup. `TestStartLinuxHardeningUsesSpecifiedSecretsPath` covers a non-default target such as `/var/lib/vole/secrets.env`.
