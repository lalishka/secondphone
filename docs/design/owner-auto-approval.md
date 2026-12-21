# Owner approval without a person

Design date 2026-12-19.

The Mac agent that signed these policies was removed in v0.4.0. The phone still accepts a policy signed by a pinned key, but no signer ships with SecondPhone.

## Goal

A connection or reconnection must finish while the owner is away. The approver becomes the owner's own machine, acting on a policy the owner wrote, instead of a person typing six digits. The default stays manual, and the policy and keys never enter a repository.

## Threat model

- The host name is public through certificate transparency. Registration is open, so a client chooses its own name and redirect addresses.
- A redirect host identifies a platform and not an account. Any ChatGPT user can produce a request that returns to the real ChatGPT address. An allow list of names and redirect hosts alone would admit strangers, so it only applies to clients that registered through the owner link.
- The owner link key is a bearer secret stored in the client's connector settings. Only its hash is on the Mac. A leak lets the holder connect as an allowed client until the owner rotates the link.
- Under `reconnect`, a client ID is a secret shared with that client. It is 132 random bits and is visible in the owner's browser during authorization.
- A local token rests on the device key file, readable only by the owner's account.
- Out of scope: a process already running as the owner, and the platform itself misusing its registration.
- Unchanged: payments and password entry stay with the owner.

## What is built: phone connector

The phone keeps a client connected for as long as it refreshes (access token 30 days, refresh token 90 days from last use, 60 seconds of grace). A person was needed only for a new registration. The phone now also accepts a policy signed by the owner's Mac, and applies it by itself, so the Mac does not have to be on when a client connects.

1. Pin, once, with a person: the owner opens a pairing window on the phone and a signer holding the owner's key sends its public key with the six digits. The phone stores the Mac's public key and answers with a pin that names this pinning. This step decides who the owner is, so it keeps the code and its lockout.
2. Policy, without a person: a signer holding the pinned key signs a policy (reconnect, link hash, allow rules), bound to that pin, with the time as serial number and an expiry of at most 400 days. The phone verifies the signature against the pinned key and refuses another pin, a serial that is not higher, an expired or malformed policy. Send it again before it expires.
3. Decision: as on the Mac. A client that still holds a token reconnects, never with more than it had. A new client must register through the owner link and match an allow rule. Anything else is held for the six digits and recorded in the phone's activity log, as are the pinning, each policy and each approval.
4. Off switch: a policy with `"autoApprove": false`, Pause, or Revoke All on the phone, which also forgets the pinned key.

The same link key works on the Mac and on every pinned phone, since they share the link hash. The app shows the pinned key under Settings: the first eight characters of the pin, which the signer also sees, when it was pinned, and the serial number and expiry of the policy. Remove this key deletes the key and the policy, withdraws codes the policy handed out that were not exchanged yet, and leaves connected clients alone. Not covered: the device flow for clients without a browser still needs the code.

Additional threats on the phone: the pairing code now also admits a key that can approve clients later, so a code given to the wrong party costs more than one client. The key is visible in Settings and can be removed there, and Revoke All removes it too. A stolen Mac device key can sign policies for every phone that pinned it until those phones revoke.
