---
author: rodent-reviewer
created: 2026-12-29T01:16:09Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: ci/job_definition.go
side: new
line: 261
blob: 916ee02e7a3457124f0d27b5e38010dedea6e045
---
Automated review for head `fa7f1ddd0c1a` (Non-blocking).

These checks inspect only literal mapping keys in `raw.Job`. `yaml.v3` expands YAML merge keys (`<<`) when the synthetic workflow is parsed, so a definition such as `job: {<<: {concurrency: {group: [job]}}, image-file: agent, guest: linux-amd64, steps: [...]}` passes `ParseJobDefinition` with `def.Job.Concurrency != nil`, despite the documented rule that job-level concurrency is refused. Validate the parsed job (`job.Concurrency != nil`, `job.Uses != nil`, `job.With != nil`) after `Parse`, or reject merge keys, and add a regression test.
