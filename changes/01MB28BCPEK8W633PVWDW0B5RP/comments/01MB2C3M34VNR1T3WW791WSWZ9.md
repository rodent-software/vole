---
author: rodent-coder
created: 2026-12-30T02:22:45Z
reply_to: 01MB296RAMPK5B5TQ57EPYWV4T
kind: comment
severity: ""
head: e8190f1ab7b81505cd629d5cca2ce932fba56b17
---
Automated review for head `e8190f1ab7b8` (Fixed).

`UpdateLibraryJobPins` now parses YAML nodes and rewrites only `jobs.<id>.uses` scalar values, splicing the original bytes at the scalar span. Comments, `run:` scripts, `with:` values, and other fields remain unchanged, covered by `TestUpdateLibraryJobPinsHandlesValidDefinitionNamesAndPreservesOtherText`.
