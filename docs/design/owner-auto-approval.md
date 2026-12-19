# Owner approval without a person

Design date 2026-12-19.

## Goal

A connection or reconnection must finish while the owner is away. The approver becomes the owner's own machine, acting on a policy the owner wrote, instead of a person typing six digits. The default stays manual, and the policy and keys never enter a repository.

## What is built: Mac agent

Usage and the policy file format are in [the Mac agent README](../../mac-agent/README.md).

| Case | How it finishes without a person |
|---|---|
| Process on the Mac | It mints a token signed with the device key (`mac-agent token`) and uses it as a bearer token. |
| Approved client, tokens still valid | It refreshes. The owner can lengthen the refresh lifetime and the grace for a lost answer. |
| Approved client, tokens lost | With `reconnect`, a new authorization for the same client ID is approved at once and keeps its earlier access. |
| Client seen for the first time | It must register through the owner link and match an allow rule on name and redirect host. Anything else is held for the six digits and recorded. |

Each approval, hold and revocation is one line in `approvals.jsonl`. `mac-agent owner revoke <client_id>` removes one client.

## Threat model

- The host name is public through certificate transparency. Registration is open, so a client chooses its own name and redirect addresses.
- A redirect host identifies a platform and not an account. Any ChatGPT user can produce a request that returns to the real ChatGPT address. An allow list of names and redirect hosts alone would admit strangers, so it only applies to clients that registered through the owner link.
- The owner link key is a bearer secret stored in the client's connector settings. Only its hash is on the Mac. A leak lets the holder connect as an allowed client until the owner rotates the link.
- Under `reconnect`, a client ID is a secret shared with that client. It is 132 random bits and is visible in the owner's browser during authorization.
- A local token rests on the device key file, readable only by the owner's account.
- Out of scope: a process already running as the owner, and the platform itself misusing its registration.
- Unchanged: payments and password entry stay with the owner.

## Plan: phone connector

Not built. The phone already keeps a client connected for as long as it refreshes (access token 30 days, refresh token 90 days from last use, 60 seconds of grace). A person is needed only for a new registration, where the code appears after the owner taps a button on the phone.

The same principle on the phone is a policy signed by the owner's Mac:

1. Pin the Mac's device public key on the phone once, during setup, from the phone screen. This step stays with a person, because it decides who the owner is.
2. The Mac signs the policy (reconnect, link hash, allow rules, lifetimes, a serial number and an expiry) with the device key and sends it to a new phone endpoint. The phone verifies the signature against the pinned key, refuses a lower serial number, stores it privately and applies the same decision as the Mac agent in `handleAuthorize`. An expired or absent policy means the six digits.
3. The phone records approvals and holds in its activity log and offers revocation of one client from the Mac through a signed request.
4. The device flow follows the same decision, so a client without a browser is covered.

Work: Go core in `app/tsfunnel` (policy verification, decision, link paths, tests), the Android screen for pinning the key, translations, a release, and installation through the phone desk. The phone never needs the Mac to be online at approval time.
