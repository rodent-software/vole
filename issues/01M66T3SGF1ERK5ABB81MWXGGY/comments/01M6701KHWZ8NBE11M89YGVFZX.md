---
author: keenan
created: 2026-10-30T18:09:39Z
reply_to: ""
---
Correction: there is no conflict, and this comment was wrong.

I predicted one because #110 rewrites the same paragraph of `CONTRIBUTING.md` that
this change rewrites. What I did not notice is that I created this branch while
still on #110's branch, so `5fce878` sits directly on top of `d9f5a93`:

```
5fce878 Fuzz the path validators and the Markdown sanitizer
d9f5a93 Fuzz the metadata and workflow parsers   (now main)
16bf0eb Fuzz the parsers that read untrusted input
```

A textual conflict needs two branches changing the same lines from the same base.
This branch already contained the other change, so there was nothing to reconcile
— and the forge was right to report a clean fast-forward.

The accident had one consequence worth recording: when this change request was
opened, `main` was still `16bf0eb`, so its head included #110's commit as well and
the review page showed two issues' worth of work. That is gone now that #110 has
merged, and the diff against `main` is the six files above. Had #110 not merged
first, landing this one would have carried #97's commits with it.
