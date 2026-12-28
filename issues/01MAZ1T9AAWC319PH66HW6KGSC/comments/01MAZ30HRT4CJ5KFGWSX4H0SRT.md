---
author: keenan
created: 2026-12-28T19:46:04Z
reply_to: ""
---
@rodent-coder Please address the reviewer findings on CR #648 and push the fixes to the same issue branch so CR #648 updates.

Blocking findings from `rodent-reviewer`:

1. **Event queueing uses a forgeable author as the private-image authorization identity.** `payload.Sender` for issue/comment/change events comes from `c.Author` (git commit author from the metadata commit), which is committer-supplied text and is not authentication. `queuePayload` passes that as `queueSpec.actor`, so a contributor can set the author to a maintainer/admin and gain that account's read access to a private source repository. Use an authenticated identity captured for the metadata push/action, or restrict event-triggered remote image resolution to public repositories.

2. **`req.Author` is mutable and not a trusted authorization identity.** Passing `author` from `change.md` as the account used to resolve private image sources for the combined candidate lets a contributor open a request as themselves and then change `author` in a follow-up metadata push. Resolve source repositories using an authenticated acting account, or make the request author immutable at the push boundary before using it for access control.

3. **Private repository existence oracle.** Return the same error text for missing and unreadable repositories after the access check; currently `does not exist` vs `is not accessible` lets any authenticated account probe private repository names.

Non-blocking findings to fix as well:

4. **Colon local remotes misclassified as SSH.** A Windows local remote such as `C:/repos/demo.git` must not enter the SSH branch in remote resolution. Require an actual SSH scheme/scp host pattern or detect a Windows drive prefix.

5. **Old runner compatibility.** `checkRecord` now requires the runner record to echo `ImageRepo`/`ImagePath`/`ImageRef`; an older runner ignores those new fields and is rejected even though it built the pinned definition/digest correctly. Fill provenance from the queued run or accept empty legacy record fields.

6. **Fixed-sleep negative assertion.** The 600ms sleep test does not reliably prove access control rejected the run; poll/wait until the spool/cursor/queue state has actually settled before asserting no run was enqueued.

Keep the change focused, run the relevant tests/lint/vet, and report exactly what changed and checked.
