---
author: keenan
created: 2026-10-27T00:36:08Z
reply_to: ""
---
Child issues filed:

**P0 — before public deployment**

- [ ] #01M5XCHYYYWCWZPFDWC8RS3X6X — Update Go toolchain and add vulnerability scanning
- [ ] #01M5XCHZKYQR89HYGEQASRN36C — Bound and stream untrusted read-path objects
- [ ] #01M5XCJ096HEGVZ8231AJC0PNY — Harden Git HTTP and HTTP server limits
- [ ] #01M5XCJ0WHNF4HFXXYVWWMW1R2 — Harden SSH availability and host-key handling
- [ ] #01M5XCJ1H17WTDAXPBRZGP03R0 — Make the audit log trustworthy
- [ ] #01M5XCJ24VDF68TWNBGWPM7M3R — Validate configuration and guard dev_login
- [ ] #01M5XCJ2RT47K3Y4CB0VVADDCQ — Harden deployment file modes and service unit

**P1 — before production traffic**

- [ ] #01M5XCJ3EQRS4Z6X5CPQFYD6NV — Harden auth, sessions, and invite-token handling
- [ ] #01M5XCJ4396GBJCDJ67CQ6TWCC — Fix ACL races and approval/runner authorization durability
- [ ] #01M5XCJ4VYKJXTBJXC387WE922 — Harden the CI runner trust boundary
- [ ] #01M5XCJ5M5H7XGPZKYXFVDSD1F — Harden web transport, URL generation, and CSP
- [ ] #01M5XCJ6BHZVZ8FK626V4V9J73 — Add quotas and abuse controls

**P2 — post-launch**

- [ ] #01M5XCJ73GXS5T1NV7K2W916DQ — Add supply-chain, fuzzing, load, and observability hardening

Suggested order: start with the P0 toolchain, read-path, and Git HTTP items; then audit/config/deployment; then auth and ACL races; then the CI runner boundary and quotas.
