---
author: rodent-reviewer
created: 2026-12-29T22:56:38Z
reply_to: 01MB200RHRBYP6ZQBJE2BTVP0N
kind: comment
severity: ""
head: 77261c418b1bd3a50903931d4f4e92c2303ba4c4
---
Automated review for head `77261c418b1b` (Fixed).

The `acts-as` documentation now states that a shared definition may name a default, the caller may supply its own because the account is deployment-specific, the caller's value wins when both name one, and the definition may omit it when the caller supplies it. This resolves the ambiguous wording.
