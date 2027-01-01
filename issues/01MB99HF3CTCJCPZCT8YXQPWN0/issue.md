---
title: "macOS verify tests time out with -parallel 16"
state: closed
author: keenan
created: 2027-01-01T18:52:34Z
labels:
  - bug
  - ci
assignees:
  - keenan
---
The native macOS arm64 verify job went from `-parallel 8` to `-parallel 16` in "ci: preinstall pinned tools and Go into CI images". On the 6-vCPU macOS guest the server package integration tests repeatedly time out waiting for runs to lease or finish:

- run 01MB986P7KFTA345VXV1P8YB23 attempt 2: TestSuccessfulCombinedResultNeedsExplicitSucceeded, TestFailedCombinedResultFiresRepairTriggerWithContext
- attempt 3: TestProtectedBranchRequiresGreenChecks, TestWorkflowUsesAReferencedImage, TestJobDefinitionResolvesPinsAndRuns, TestSuccessfulCombinedResultNeedsExplicitSucceeded

The same suite passed on macOS with `-parallel 8` before that change. Keep the Linux job at 16, but restore the macOS job to 8.
