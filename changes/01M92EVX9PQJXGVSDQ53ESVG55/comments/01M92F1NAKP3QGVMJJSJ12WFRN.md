---
author: keenan
created: 2026-12-05T06:42:43Z
reply_to: ""
---
Verified end to end through the live Paca runner, not just the fake CLI:

- repository secret `PACA_TEST_SECRET` set on `paca`;
- temporary manual workflow declared it and asserted the value;
- run `01M92EWN55B812NTTA0MAJY588` succeeded in 16s on `tahoe-base`;
- log shows `secret reached the step`, with the value redacted;
- test secret and temporary branch removed afterwards.

This is the path a signing certificate/password will use. The runner service was
restarted on this build before the test.
