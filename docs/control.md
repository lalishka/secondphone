# Stay in control

[SecondPhone](../README.md) · [한국어](control.ko.md)

Everything here is on the phone, in the SecondPhone app.

| You want to | Where |
|---|---|
| Pause control and webhooks | Tap **Pause** on Home or in the notification, or press and hold the control indicator at the top of the screen. A single tap on the indicator does nothing |
| Disconnect one assistant | Home → **Connected clients** → **Revoke** next to it |
| Let a connected AI approve new AIs and revoke them | Home → **Protection & activity** → **AIs connect other AIs** (on for a new install; off on a phone that updated, until you turn it on), or `secondphone approve --by-ai on\|off` over the cable. The phone shows a notice each time ([details](security.md#approval-by-a-connected-ai)) |
| Let AIs use the SecondPhone app itself | Home → **Protection & activity** → **AIs use SecondPhone's screen** (on for new installs from 0.6.0, unchanged on update, [what it means](#ais-on-secondphones-own-screen)) |
| Disconnect everything | Home → **Connected clients** → **Revoke All** |
| Keep the AI out of an app | Home → **Protection & activity** → **Protected apps** → **Change** and pick the apps. **Protect sensitive apps** above it must stay on (it is by default) |
| See what an assistant did | Home → **Protection & activity** → **Recent activity** → **View** |
| Know when an AI takes a file off the phone | From 0.5.0, where AIs can take files: a notice names the file and the AI before it leaves. **Pause** on Home stops it ([details](security.md#files)) |
| Show when an assistant is in control | Home → **Protection & activity** → **Control indicator** |
| Switch a script or recipe off | Settings → **Scripts** → tap it → **Disable** |
| Use another relay | Settings → **Network** → **Relay address (host:port)** → **Save & Restart** |
| Update the app | Settings → **Updates** |
| Report a problem | Settings → **Report a problem** |

**Protected apps** is the only list that blocks apps. A new install starts with the payment, bank and securities apps SecondPhone knows; an update adds them once and keeps your own changes. A protected app is not opened, read, captured or touched, and its notifications are neither listed nor answered.

## Pause

The AI is stopped the moment you press **Pause**, before the phone asks **Pause SecondPhone?**

- **Pause** keeps it stopped. **Cancel** lets the AI use the phone again.
- Closing the question, leaving it, the screen going off, a crash or a restart all leave it paused.
- On a locked phone there is no question: it just pauses. The same goes for the notification while the accessibility service is off. While paused there is a second notification, which makes no sound but stands out from the silent ones. Press **Resume** in either, or tap one to open Home, where **Resume** is; the tap alone ends nothing. On a locked phone you unlock it first.
- What was running ends when you press Pause, also after **Cancel**: a list of steps, the rest of several calls sent at once, a script, a call sent on to another phone, an update an AI started, a relay trial, a waiting approval over USB, a file on its way, and on Android 10 and older the permission to capture the screen. Nothing goes on by itself, since you may have changed the screen meanwhile. The AI is told to read the screen again and go on from there.
- A tap that was already on its way when you pressed can still land, also on another phone. If text had just gone in, the AI is told that it did and that nothing was submitted.
- **Resume** in the notification ends the pause it was shown for, not a later one. A button shows what it does: **Pause** on Home never resumes, even if it is a moment behind.
- If the phone cannot save the pause (storage full), it is paused all the same, and the question, Home and the notifications say that a restart may end it. The warning goes once it is saved after all.
- An AI cannot answer the question or press **Resume** in the notification, also where AIs may use SecondPhone's screen. `secondphone pause` over the cable asks nothing.

Resume on the phone, or with `secondphone resume [--serial SERIAL]` over adb. An assistant cannot resume it unless you switch on **Resume by an AI** on the phone (off by default); then one with control access can call `phone_resume`. Resuming restores access for all connected assistants and is recorded in Recent activity. When an AI or the cable resumed it, the phone also shows a notification.

While paused, `setup` stops and asks you to resume first, and `doctor` reports **Paused**.

Uninstalling SecondPhone or clearing its data ends all access and starts over. The phone's address comes from a key kept in the app's storage, so a later install gets a new address and every assistant has to be connected again. To stop for a while, use **Pause**.

## AIs on SecondPhone's own screen

New installs from 0.6.0 let an AI with control operate SecondPhone itself, including removing app protections and approving other AIs. Updates keep the existing setting. Turn off **AIs use SecondPhone's screen** under **Protection & activity** to block this. To prevent an AI from approving another AI, turn off **AIs connect other AIs** as well. An AI can turn screen control off. Only you can turn it back on by tapping **Turn on** on the phone. On Android 8 through 10 the pairing code stays folded while screen control is on until you tap **View**. Tap **Hide** to take screenshots again.

**The risk:** an AI that is tricked, for example by text on a web page, could approve a stranger's AI, take apps off your protected list, switch their protection off altogether or clear Recent activity. Leave it off on a phone where that matters more than the convenience.

What stays closed while it is on:

- **The pairing code and the webhook's address and secret.** You still see the code on the phone; in a screenshot its place is black. The two webhook fields show dots, to you as well. An AI's tap on **Copy** next to the code does nothing.
- **Pause.** While paused no AI reads or taps anything, and its tap from right before the pause does not press **Resume**.
- **Two switches only your own hand turns on:** this one and **Resume by an AI**. An AI can switch them off.
- **The hour of Hub calls: 1 hour after opening.** Neither an AI's tap nor its switching the limit on starts it, since it stands for you being there.

On a phone behind a hub, that phone's own switch counts.

## Report a problem

Settings → **Report a problem** shows the text of a public GitHub issue before anything opens. You can change or delete all of it. **Open GitHub** opens our form in the browser with that text filled in, and you post it yourself. The app never sends a report, an error or a log by itself.

It fills in the app version, the phone model, the Android version and the name of the last error, from a fixed list of names. If the app crashed, it adds the kind of error, the place in our code, the version and the day; the phone keeps only that, not the error's message. It never fills in the phone's address, codes, tokens, the names of your AIs or apps, or anything from the screen or Recent activity's entries. If your own text looks like it holds an address, a code or a password, the app says so once; the decision is yours.

You need a GitHub account. **Copy text** keeps the text for later or for another device; an AI that may use your phone can read the clipboard. A connected AI cannot open or read this window, unless you let AIs use SecondPhone's screen. Once the browser is open it is a page like any other: an AI that may use your phone can use it too, so pause first if one is at work.

## What protects the phone

What an approved assistant can do, and what to weigh before you connect one, is in [Know the risks](../README.md#know-the-risks). What stands between the internet and the phone:

- **End-to-end TLS.** TLS ends on the phone. The relay forwards encrypted bytes and does not hold the certificate key.
- **Pairing on the phone.** New clients need a code that the phone shows for 10 minutes after you tap **Connect a new AI**, and can be approved as read-only or with control.
- **Pause, revoke, protect.** The table above.
- **A checked install.** The setup command installs only an APK that matches the release checksum and is signed with the release certificate. See [What setup does](install.md#what-setup-does) and [Verify your download](install.md#verify-your-download).
- **Signed only in CI.** Releases are built, signed and given build provenance by GitHub Actions; the signing key is an environment secret usable only from a version tag. See [docs/distribution.md](distribution.md).

[docs/security.md](security.md) describes the model and its limits, including what the relay operator can and cannot do. To report a vulnerability, open a [private security advisory](https://github.com/sweetheart-dev/secondphone/security/advisories/new) instead of a public issue.
