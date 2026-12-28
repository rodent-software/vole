---
author: keenan
created: 2026-12-28T20:22:52Z
reply_to: ""
---
@rodent-coder The reviewer found more authorization-binding gaps in the actor-based private-source resolution (`a43e2adb`), including contributor retargeting `head_ref`, maintainer pushes into another account's contributor namespace, and forged `author` on request creation. Rather than layering more identity plumbing onto this feature, let's narrow the v1 security model.

Please simplify cross-repository image resolution as follows:

- **Cross-repository image references resolve from public repositories only, anonymously, in every queue path.** Do not use `payload.Sender`/`c.Author`, `req.Author`, `req.HeadRef`, `approver`, the ref owner, or any reconciliation actor to read a private source repository.
- A missing, private, or otherwise inaccessible source repository must fail with the same non-disclosing error. Remove or simplify the actor-based resolver plumbing and reconciliation audit-log identity recovery that only existed to support private-source resolution.
- Keep the independently-useful hardening (request author immutability, non-disclosing missing/inaccessible error) only if it is still correct and tested, but it must not be the access-control mechanism for image sources.
- Ensure regular pushes, event-triggered runs, combined-results, Allow CI, and reconciliation all reject private/inaccessible cross-repository image sources regardless of the triggering identity, and log clearly.
- Add regression tests covering combined-result and Allow CI paths with a private source repo, and update docs to state that shared image sources must be public in this version (private shared images can be a follow-up if we need them).

This should also resolve the `unknown` reconciliation sentinel finding because source resolution no longer depends on recovering an actor. Run the relevant tests/lint/vet and report the checks.
