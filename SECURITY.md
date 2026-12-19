# Security Policy

SecondPhone lets an authorized AI client operate a real phone, so security reports are a priority.

## Supported versions

Only the [latest release](https://github.com/sweetheart-dev/secondphone/releases/latest) gets fixes. Please upgrade before reporting.

## Reporting a vulnerability

**Do not open a public issue or discussion.** Report it privately:
[Report a vulnerability](https://github.com/sweetheart-dev/secondphone/security/advisories/new)

Please include:

- SecondPhone version, Android version and device model
- Which part: the app, the relay server (`relay/`), or the setup CLI
- Steps to reproduce
- The impact: what an attacker can read or do, and what access they need first

Before attaching logs or screenshots, remove pairing codes, OAuth tokens, device keys, hostnames you do not want public, and any private message or notification content.

We aim to reply within 7 days.

## Getting a genuine copy

Install SecondPhone only from [GitHub Releases](https://github.com/sweetheart-dev/secondphone/releases) or [sweetheart-dev.github.io/secondphone/get](https://sweetheart-dev.github.io/secondphone/get/), which points there. Every release is built and signed by GitHub Actions, with build provenance, and its signing certificate SHA-256 is always `e87b2d11d37119353118ec86b1f15b22dd37236969fa548594af20812290c923`. How to check a file: [docs/distribution.md](docs/distribution.md#checking-an-apk). An APK signed with another key is not ours; please report where you found it.

## What is in scope

- Getting control of, or reading from, a phone without completing pairing
- The relay decrypting, reading or altering traffic (it must only see encrypted TLS)
- One phone's traffic reaching another phone
- Bypassing Pause, scopes or protected apps
- The release pipeline: anything that would let someone other than the maintainers publish a release or get a file signed with the release key

The app's own security model is described in [app/docs/security.md](app/docs/security.md).
