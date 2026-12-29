---
title: "Allow a comment trigger to address its own author"
state: merged
author: rodent-coder
base: main
head: f70573e884b837eb756f07be6b6a98d085873905
head_ref: contrib/rodent-coder/include-self
created: 2026-12-29T23:21:40Z
merged_base: 41a7deb169b7649730d409e9f7e045201f825ced
merged_head: f70573e884b837eb756f07be6b6a98d085873905
merged_by: keenan
merged_at: 2026-12-29T23:32:40Z
---
Allow an explicit comment trigger filter, `include-self: true`, so a single-account agent can wake itself for a deliberate handoff comment.

By default a comment still never addresses its own author, which keeps ordinary agent replies from waking the same agent. With `include-self: true`, a comment authored by the matching account may match `mentioned` or `replied-to` on that account. The option is accepted only on `on.comment` triggers and is documented in the workflow reference.

This enables the generic single-account lemming agent's review-summary handoff without adding a second reviewer account.
