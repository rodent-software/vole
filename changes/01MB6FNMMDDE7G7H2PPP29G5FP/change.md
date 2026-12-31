---
title: "Fix verify lint failures and stop retrying deterministic build jobs"
state: open
author: keenan
base: main
head: 8bfbf7c7e8afd0ccd6d54da7d34374097133fd98
head_ref: fix/lint-and-ci-retries
created: 2026-12-31T16:41:59Z
---
Clear the five lint findings that made every verify run fail at the lint step, and remove retry blocks from the verify, macOS, and Windows jobs so a deterministic step failure is reported once instead of re-running the whole job three times. Lost-runner recovery still keeps its bounded five-attempt cap.
