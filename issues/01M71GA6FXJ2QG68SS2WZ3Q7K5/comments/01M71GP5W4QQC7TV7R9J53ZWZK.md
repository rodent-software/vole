---
author: keenan
created: 2026-11-10T01:20:46Z
reply_to: ""
---
Fixed in #263 (`01M71GENHTB7EK2GS84YQMDEQQ`): `fixture.runnerCmd` builds every runner a test spawns with `--disk-reserve 0`, and the reason is in a comment there.

CI on the branch passed (`01M71GEDW1AWY3QYHG29BW65J2`, test step 2m39s, all steps ok), and the suite now passes locally in the `file:verify` image with `--tmpfs /tmp:size=1g`.
