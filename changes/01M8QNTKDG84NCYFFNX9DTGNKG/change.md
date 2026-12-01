---
title: "Fix the Releases table borders around the Channels column"
state: merged
author: keenan
base: main
head: bbbfad25f18c22f6b3362a243c00beaff110d0e0
head_ref: fix-releases-channels-cell
closes:
  - 01M8QNH16E5SJ04T6NZJMJQK09
created: 2026-12-01T02:09:33Z
merged_base: 0a12642f6c01236d1fbd4ee06aaa2bd2283c6bf0
merged_head: bbbfad25f18c22f6b3362a243c00beaff110d0e0
merged_by: keenan
merged_at: 2026-12-01T02:11:24Z
---
The Releases table drew its row separators as fragments around the Channels
column: the line stopped before the column, and a row with no channel left a
short detached dash in the gap.

`.label-row` is `display: inline-flex`, and the template put it on the `td`
itself. A cell with any other display is no longer a table cell: the browser
wraps it in an anonymous cell, so the column contributes no border and the
element's `border-bottom` is painted over its own text instead. Wrapping the
labels in a div inside the cell — the pattern `issues.html` already uses —
keeps both the flex row and the cell.

`TestTableCellsKeepTheirDisplay` reads the display each class sets in
`vole.css` and fails if a template puts a class with a non-table display on a
`td` or `th`, so the next label cell does not bring back the anonymous-cell
border. I checked the new test fails on the old markup.

Verification: `vole workflow check`, `vole workflow run verify` (all jobs pass),
and the Releases page in a throwaway instance with two channels and four
releases, where the separators now run unbroken across every column.

Fixes #400
