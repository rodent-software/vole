---
title: "Show runner setup as a job step instead of in the duration card"
state: closed
author: keenan
created: 2026-12-09T17:39:52Z
labels:
  - ci
  - web
assignees:
  - keenan
---
The run page draws a run's setup failure inside the Duration card, above the step list. That is not where a build error belongs: the card is a clock, and a reader looking for why the machine could not start the job has to read a paragraph beside the duration.

Record the runner's own setup as a step (checkout, image build/pull, environment, services) so it appears first in the job's step list with its own duration and log range. A setup failure's message then lands in that step, open on load, and the Duration card keeps only the status note. The setup step also makes the image build visible while it runs, and gives a run page a place to say how long the machine took before the workflow's first step.
