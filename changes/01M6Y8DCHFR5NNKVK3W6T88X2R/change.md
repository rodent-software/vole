---
title: "Unify the web UI's empty states"
state: merged
author: keenan
base: main
head: c7b9094f5cc912efc16e337123d32d51fe99e1d6
head_ref: web-empty-states
created: 2026-11-08T18:58:26Z
merged_base: 6ce635a84ad5d5d0c862d4deb4d46489dc97c677
merged_head: c7b9094f5cc912efc16e337123d32d51fe99e1d6
merged_by: keenan
merged_at: 2026-11-08T19:01:35Z
---
The web UI used two shapes for an empty region: the dashed `.empty-state`
box on some lists and bare `.muted` paragraphs on others. Some of those
empty states also repeated controls that were already in the filter row
directly above them.

This standardizes full-region empty states on `.empty-state`, keeps the
compact line inside sidebars, cards, trees, and table cells muted, and
removes the links that duplicated the filters: the merged/closed change
links, the closed-issue link, the clear-filter links, the users directory's
"Show everyone", and the signed-out home page's duplicate sign-in buttons.

The issue and change discussion empty state no longer prints a CLI command.
The composer is on the page, so a reader can comment without cloning.
