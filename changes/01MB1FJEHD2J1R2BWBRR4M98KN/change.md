---
title: "Pin shared workflows to the worker image build fix"
state: merged
author: keenan
base: main
head: 2c99680d40fa9b3340336bf4d2137c5fd9efd88f
head_ref: ci/pin-image-fix
created: 2026-12-29T18:04:02Z
merged_base: e1b4aa39d35b5fb79ee00c6bcb5ccf68e097ce94
merged_head: 2c99680d40fa9b3340336bf4d2137c5fd9efd88f
merged_by: keenan
merged_at: 2026-12-29T18:17:43Z
---
Pin shared workflows to lemming `e360f571ad113e147767082b074e9ad21f7c46c0`.

That commit fixes the worker-image build: Go 1.27.5 matches Vole's toolchain and the pinned Vole CLI builds with `-p 1` within the image build memory budget.
