---
title: "Pin shared workflows to the worker image artifact fix"
state: merged
author: keenan
base: main
head: 2d360a89246d51a1b8a3785fa5fc80958a44798e
head_ref: ci/pin-image-artifact
created: 2026-12-29T18:34:43Z
merged_base: 2c99680d40fa9b3340336bf4d2137c5fd9efd88f
merged_head: 2d360a89246d51a1b8a3785fa5fc80958a44798e
merged_by: keenan
merged_at: 2026-12-29T18:46:24Z
---
Pin shared workflows to lemming `7ee433859802baba826deae67972f17f68e0da70`.

That commit makes the worker image download the pinned thread-aware Vole CLI release artifact instead of compiling Vole inside the image-build VM.
