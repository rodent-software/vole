---
title: "Fix standard theme contrast failures"
state: closed
author: keenan
created: 2026-12-19T20:31:23Z
labels:
  - web
---
The standard Vole theme still misses WCAG AA contrast for normal text: --fg-faint is 3.40-3.75:1 on the surface tokens, --syn-comment is 3.80-4.19:1 on code surfaces, and white --accent-fg on --accent is 3.13:1. Raise the text/syntax token values, switch the accent foreground to the dark ground colour, sync the docs theme, and add a Go contrast regression test.
