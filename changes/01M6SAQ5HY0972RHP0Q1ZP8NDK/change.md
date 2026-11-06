---
title: "Offer passkeys through conditional UI and require discoverable credentials"
state: merged
author: keenan
base: main
head: ad79b7abded893d0771eaf80de555a1236f17474
head_ref: passkey-autofill
closes:
  - 01M6SAK9STFGJ7PECY7ET8277N
created: 2026-11-06T21:02:31Z
merged_base: 806106f267a6530d46be348bc7cff3a3e464e44f
merged_head: ef0b1b3e6f736bd8acdeb706a91d6293db0c53b8
merged_by: keenan
merged_at: 2026-11-06T21:08:23Z
---
## Summary

Follows the Passkey Central required pattern for signing in with a passkey:
autofill/conditional UI, a working identifier-first fallback, and discoverable
credentials that autofill can find.

**Stacked on #212.** This branch is based on `security-review-fixes` because both
touch the sign-in handlers. Retarget it to `main` once #212 lands.

## What changed

- **Server:** `LoginBegin` with no username starts `BeginDiscoverableLogin`.
  `LoginFinish` uses `FinishDiscoverableLogin`, finds the account by credential
  id, and refuses a user handle that does not match it. The account is only
  resolved after the assertion, so an empty begin reveals nothing about a name.
- **Browser:** when `PublicKeyCredential.isConditionalMediationAvailable()`
  reports support, the login page starts a conditional ceremony and calls
  `navigator.credentials.get({publicKey, mediation: "conditional"})`. A saved
  passkey can then be selected from the account field. Cancellation and a missing
  passkey are silent; the form remains the fallback.
- **Registration:** invitation, self-registration, and adding a passkey now ask
  for `residentKey: required`. New passkeys are discoverable, user verification
  stays required, and attestation stays none.
- **Docs:** the browser sign-in section explains autofill, discoverable
  credentials, and the username-first fallback for a passkey created before this
  change.

The template already had `autocomplete="username webauthn"`; the missing part was
the conditional ceremony and a discoverable server flow.

## Tests

- Empty-username begin returns no `allowCredentials` and requires user
  verification.
- Registration options ask for a resident key and user verification.
- The existing username-first flow, the #209 input bounds, and the #212 cache
  changes still pass.

`vole workflow check` and `vole workflow run verify` pass. Conditional UI itself
was checked by syntax and code review; a real browser/authenticator test is still
manual because the test suite has no virtual authenticator.

Related: #212, #213.
