# Stay in control

[SecondPhone](../README.md) · [한국어](control.ko.md)

Everything here is on the phone, in the SecondPhone app.

| You want to | Where |
|---|---|
| Pause control and webhooks | Tap **Pause** on Home or press and hold the control indicator at the top of the screen. A single tap on the indicator does nothing |
| Disconnect one assistant | Home → **Connected clients** → **Revoke** next to it |
| Let a connected AI approve new AIs and revoke them | Home → **Protection & activity** → **AIs connect other AIs** (on for a new install; off on a phone that updated, until you turn it on), or `secondphone approve --by-ai on\|off` over the cable. The phone shows a notice each time ([details](security.md#approval-by-a-connected-ai)) |
| Disconnect everything | Home → **Connected clients** → **Revoke All** |
| Keep the AI out of an app | Home → **Protection & activity** → **Protected apps** → **Change** and pick the apps. **Protect sensitive apps** above it must stay on (it is by default) |
| See what an assistant did | Home → **Protection & activity** → **Recent activity** → **View** |
| Show when an assistant is in control | Home → **Protection & activity** → **Control indicator** |
| Switch a script or recipe off | Settings → **Scripts** → tap it → **Disable** |
| Use another relay | Settings → **Network** → **Relay address (host:port)** → **Save & Restart** |
| Update the app | Settings → **Updates** |

**Protected apps** is the only list that blocks apps. A new install starts with the payment, bank and securities apps SecondPhone knows; an update adds them once and keeps your own changes. A protected app is not opened, read, captured or touched, and its notifications are neither listed nor answered.

Resume on the phone, or with `secondphone resume [--serial SERIAL]` over adb. An assistant cannot resume it unless you switch on **Resume by an AI** on the phone (off by default); then one with control access can call `phone_resume`. Resuming restores access for all connected assistants. The phone shows a notification and records the activity.

While paused, `setup` stops and asks you to resume first, and `doctor` reports **Paused**.

Uninstalling SecondPhone or clearing its data ends all access and starts over. The phone's address comes from a key kept in the app's storage, so a later install gets a new address and every assistant has to be connected again. To stop for a while, use **Pause**.

## What protects the phone

What an approved assistant can do, and what to weigh before you connect one, is in [Know the risks](../README.md#know-the-risks). What stands between the internet and the phone:

- **End-to-end TLS.** TLS ends on the phone. The relay forwards encrypted bytes and does not hold the certificate key.
- **Pairing on the phone.** New clients need a code that the phone shows for 10 minutes after you tap **Connect a new AI**, and can be approved as read-only or with control.
- **Pause, revoke, protect.** The table above.
- **A checked install.** The setup command installs only an APK that matches the release checksum and is signed with the release certificate. See [What setup does](install.md#what-setup-does) and [Verify your download](install.md#verify-your-download).
- **Signed only in CI.** Releases are built, signed and given build provenance by GitHub Actions; the signing key is an environment secret usable only from a version tag. See [docs/distribution.md](distribution.md).

[docs/security.md](security.md) describes the model and its limits, including what the relay operator can and cannot do. To report a vulnerability, open a [private security advisory](https://github.com/sweetheart-dev/secondphone/security/advisories/new) instead of a public issue.
