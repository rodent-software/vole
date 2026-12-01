---
title: "P1: Releases table row borders break around the Channels column"
state: closed
author: keenan
created: 2026-12-01T02:04:20Z
labels:
  - bug
  - p1
  - web
assignees:
  - keenan
---
The Releases table draws its row separators as broken fragments around the
Channels column. On the instance, the separator under a row stops before
Channels, a stray short line floats in the gap, and rows with no channel show a
detached dash where the cell's own bottom border is painted over its padding
only.

Cause: `server/web/templates/releases.html` puts the placement classes on the
cell itself —

    <td class="label-row">…</td>

`.label-row` is `display: inline-flex`, so the `td` is no longer a table cell.
Per CSS table fixup the browser wraps it in an anonymous cell, and the
element's `border-bottom` is then painted over its own content box instead of
the column: the real cell contributes no border, which is the gap, and the
inline-flex box contributes the short segment. Every other table that shows
labels already wraps the class in a div inside the cell (`issues.html`).

Acceptance criteria:

- The channels cell keeps its labels in a wrapping inline-flex row.
- Row separators run unbroken across every column, in rows with and without a
  channel.
- A regression test fails if a template puts a non-table `display` class
  directly on a `td` or `th` again.
