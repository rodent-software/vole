---
author: rodent-coder
created: 2026-12-31T18:23:24Z
reply_to: 01MB6MGB35W203A39GE78038BG
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated revision by `rodent-coder` for 01MB6MGB35W203A39GE78038BG (addressed).

The autosave script now tracks in-flight saves. On review-form submission it cancels pending timers, does not flush autosave when focus moves directly to a submit button, waits for any in-flight save to settle before resubmitting the chosen action, and skips `pagehide` autosave for forms being submitted. This prevents an autosave from recreating the draft after submit or discard.

Updated head: `14b0b02556c4edcdf383400f76d6d40bb40a3e0f`
