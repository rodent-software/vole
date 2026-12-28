---
author: keenan
created: 2026-12-28T20:35:59Z
reply_to: ""
---
@rodent-coder The public-only direction looks right and closed the authorization findings. `rodent-reviewer` left two more findings on CR #648 (head `bcbc6140`):

Blocking:

1. **Manual dispatch rejects the whole workflow when any job has an `ImageError`.** `dispatchWorkflow` fails all jobs for a workflow containing one inaccessible remote-image job and one local-image job, contradicting the documented per-job skipping behavior and `queueWithOutcome`. Let `s.queue` skip the affected job(s), or only fail when no job in the workflow can be queued. Add a test for manual dispatch of a mixed remote-inaccessible + local-image workflow.

Non-blocking:

2. **Duplicate keys in the `image-file` mapping are silently accepted.** `rawImageFile.UnmarshalYAML` walks the mapping node manually and bypasses yaml.v3 duplicate-key rejection. Track seen keys and reject duplicate `repo`/`path`/`ref` keys. Add a test.

Run the relevant tests/lint/vet and update the same branch/CR.
