# Updates: the app and the relay

## How a phone gets a new version

A release installs only when **two keys** agree:

1. **Key 1, the release signing key** (CI). The APK is signed with it; the app and the CLI pin its certificate (`RELEASE_CERT`), and Android refuses an update from any other signer.
2. **Key 2, the owner's approval key** (the maintainer's MacBook). `secondphone-approval.json` on the release says: this version, this version code, these exact APK bytes (SHA-256), not before this time, until this time. The app (`Approval.java`, `Ed25519.java`) and the CLI (`lib/approval.js`) pin its public key and check its signature before anything is downloaded or installed.

A stolen CI secret alone cannot ship an update, and neither can a stolen MacBook key alone: an approval names bytes that key 1 signed.

| Setting (Settings → Updates) | What happens |
| --- | --- |
| **Automatic (recommended)** | Once a day the app asks GitHub for the latest release and its approval. It installs an approved release **from the approval's `not_before` on** (24 hours after signing by default), **only while the phone is idle** (screen off, or charging), **never while paused**, and **never during an agent's task**: it waits for the screen lease, a running script, a pending approval and a file on its way to end. From 0.5.0 on, where AIs can move files: once files have kept an update waiting for a day, no new ones start for 75 minutes. Before the download and again before the install it asks GitHub once more: a newer release, or a later `not_before`, starts the wait anew. If agents keep reading for 72 hours, reads stop holding it back. Afterwards one notification says the new version, up to three lines of what changed (on a phone not in English, a pointer to the release notes on GitHub), and how to stop updates. Home shows the version and when it last updated. |
| **Tell me, I tap Update** | The same check; a notification, and the owner taps Update. |
| **Off** | The app never asks GitHub. |

A fresh app is **Off** (IzzyOnDroid's rule for self-updaters, [distribution.md](distribution.md)). `secondphone setup` turns **Automatic** on for a phone it installs, and says so; `--updates notify|off` chooses otherwise.

**Why Automatic is the default after setup:** a phone that an AI drives is reachable from the internet through the relay. A security fix that waits for someone to remember to update leaves that phone open. Automatic waits a day (time to halt a bad release) and never interrupts an agent.

**How to turn it off:** on the phone, Settings → Updates → **Off**. Over the cable: `secondphone update --mode off`.

### Over the cable

- `secondphone update --check`: what is out, and whether it is approved. Changes nothing.
- `secondphone update`: checks both keys, asks the phone to stop taking screen work (refused while an agent works or the phone is paused), installs with `adb install -r`, and checks the version. It does not wait for `not_before`; a halted or expired approval stops it. Like `setup`, it also lifts what stops the app in the background (Restricted in the battery settings, Android's pause of unused apps), also when the phone is up to date. A phone that updated without a cable says on Home when Battery is Restricted. The pause of unused apps (Android 12 and newer) needs nothing from you: Android passes over SecondPhone while its accessibility service or notification access is on. From Android 13 on, Settings then shows that switch off and greyed out. An update the phone installs by itself changes neither setting.
- `secondphone update --mode auto|notify|off`, `--hub on|off`: set how the phone updates itself, and whether its hub may start an update (also needs **Let agents update SecondPhone**). These go through an adb-only provider (`UpdateProvider`, shell UID only); no AI can reach them.

**Let agents update SecondPhone** (on by default since 0.4.4): an agent that may control the phone can start an update with `phone_update`, on the phone itself or through the hub (`device`). It downloads and installs the latest approved release **now**: no day's wait, no idle or charging condition; both keys are still checked. Through a hub it also needs the phone's hub switch (`--hub`, on by default since 0.4.4); a main phone (mp…) follows the same switches. The owner turns either off: the switch in Settings → Updates, or `--hub off` over the cable. Automatic mode keeps its day's wait.

## The approval file

```json
{"format":1,"key":"k1","payload":"<base64 JSON>","signature":"<base64 Ed25519>"}
```

The signature covers `secondphone-approval-v1\n` followed by the payload bytes, so it fits nothing else. The payload:

| Field | Meaning |
| --- | --- |
| `package` | `dev.sweetheart.secondphone` |
| `serial` | Unix seconds when signed; a phone never accepts a lower serial than one it saw, and the same serial must carry the same payload (no rollback, no swap) |
| `version`, `version_code` | The release; the downloaded APK must say the same |
| `apk` | SHA-256 of the APK per ABI (`arm64-v8a`) |
| `not_before`, `expires` | Automatic installs wait for `not_before` (24 hours after signing by default), and read it again right before the install; `expires` is 90 days |
| `halt` | `true` stops every install of this version, up to the last moment before commit |
| `notes` | Up to three lines of what changed, in English, shown after the update on a phone in English |

### Signing a release (maintainer)

1. Push the tag. CI builds, signs (key 1) and attests the APK, then uploads it with `SHA256SUMS.txt`. The npm package waits for owner approval.
2. Review what changed since the last tag (`git log -p vA..vB`), then on the MacBook: `node app/scripts/release-approve.mjs approve vX.Y.Z`. It downloads the release, checks key 1, `SHA256SUMS.txt` and GitHub's attestation that `release.yml` built it from that tag and commit, checks that GitHub's tag is the commit this checkout has on `main`, then signs the approval, uploads it and starts `npm-publish.yml` on the tag, which checks the approval again before the CLI goes to npm. **It runs nothing from the tagged tree** (no build script, no `go build`): the account holds key 2, and a build script could read it. No password prompt and no hardware tap: the key is a file.
3. Update phones in this order: first your test phone, the one you can spare for checks, with the cable in or a person at it, so Google Play Protect's first scan is answered there and you can try the new version before relying on it; then the rest remotely with `phone_update`. Phones you rely on every day, and the hub, go last, at a moment they are not in use. If only an everyday phone is on the cable, still start with the test phone. The first install of a release can stop at Play Protect until someone taps **Scan app** ([below](#google-play-protect-at-an-update-without-a-cable); seen again on sp2 with 0.4.7). It is not only the first phone: with 0.4.12 the test phone installed without the dialog and the second phone, the owner's, stopped at it. So update a phone someone is holding, or one on the cable, when you can.
   Gather fixes into one release instead of shipping several versions in a row: every release is one more first-install scan.
4. To stop a bad release: `node app/scripts/release-approve.mjs halt vX.Y.Z`. Phones stop before installing, also mid-download.

### The key file

- `~/.config/secondphone/release-approval.key` (PKCS#8 PEM), mode 600, folder 700, outside git and outside any backup. `release-approve.mjs create-key` makes it once and never overwrites it; it refuses a key file that others can read. Its value is never printed.
- **Risk:** a stolen or unlocked MacBook gives the key, and so does any program running as that user: malware, or an AI agent session that runs without asking and follows injected instructions. The same account can push tags, which CI signs with key 1. Keep agent sessions with full permissions away from `release-approve`. Keep key 1 (`release.p12`) only in CI, not in this folder, so the MacBook alone never holds both keys. Back up key 2 once to a private place outside git; losing it means reinstalling every phone by cable.

### Lost or leaked key: rotation

- The app pins a **list** of keys (`UpdateRules.APPROVAL_KEYS`, `lib/approval.js`). A new key comes only in an app update approved by a key that is already on the list.
- **Planned rotation:** create the new key, add its public key next to the old one in both lists, release that version approved with the old key, then remove the old key in the next release.
- **Leaked key:** release at once with the leaked key removed and a new key added, approved with the leaked key one last time (phones only trust keys they already pin). Until then, anyone with the leaked key still needs key 1 to ship anything.
- **Lost key (no copy):** phones cannot take an approved update any more. Install over the cable: `secondphone setup --usb --apk FILE` with a new build and its approval, or uninstall and install fresh (a fresh install gets a new address). Keep an offline copy of the key file to avoid this.

### Threat model (short)

| Who | Can | Cannot |
| --- | --- | --- |
| Someone with CI secrets (key 1) | Publish a signed APK | Make phones install it: no approval |
| Someone with the MacBook key (key 2) | Sign an approval | Point it at an APK key 1 did not sign; Android and the app refuse other signers |
| GitHub, or a network attacker | Withhold or delay releases | Swap bytes: the approval names the SHA-256; replay an old approval (serials only go up) |
| An AI connected to the phone | Start `phone_update` if allowed | Pick a file or version; change the update mode (adb only) |
| A hub | Start the update of a phone that allowed it | Do so on a phone that did not |

## Does accessibility survive an update?

**Yes, for an in-place update with the same signer**, by the Android framework source:

- An update over an existing install arrives as `ACTION_PACKAGE_REMOVED` with `EXTRA_REPLACING`, which `PackageMonitor` turns into `onPackageUpdateStarted`, not `onPackageRemoved` ([PackageMonitor.java](https://android.googlesource.com/platform/frameworks/base/+/refs/heads/main/core/java/com/android/internal/content/PackageMonitor.java)).
- In [AccessibilityManagerService.java](https://android.googlesource.com/platform/frameworks/base/+/refs/heads/main/services/accessibility/java/com/android/server/accessibility/AccessibilityManagerService.java), only `onPackageRemoved` (an uninstall) and a force stop remove a service from `Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES`. `onPackageUpdateFinished` reloads the installed services and binds "new versions of them" again.

So the service stays enabled and is bound again once the update finishes. What loses them: uninstalling first, or installing a copy signed by another key (Android refuses that as an update). Updates through `setup --usb` and the in-app updater are in place.

Restricted settings (Android 13+) block *turning on* accessibility for an app installed outside a store-style installer; they do not switch off a service that is already on. The in-app updater uses a `PackageInstaller` session.

**Not yet checked on a device (owner's turn):** on the Galaxy (sp1), with accessibility on, update from v0.3.2 to v0.3.3 with `setup --usb`, then check that Settings → Accessibility still shows SecondPhone on and that an AI's `phone_status` works without any step on the phone. Manufacturers can change framework behaviour, so this is the check that counts.

## Google Play Protect at an update without a cable

Seen on 2026-12-22 with 0.4.5: the first phone to install the new release through `phone_update` (sp1, the hub, updating itself) stopped at Play Protect's **App scan recommended** ("Play Protect has never scanned this app"), with **Scan app** and **Don't install**. SecondPhone cannot answer it: the dialog belongs to Google Play, and SecondPhone is mid-install. Choosing **Scan app** (protection stays on) showed **Judged safe** and **Install**. The next two phones (sp2, mp1) installed the same APK through the hub minutes later with no dialog.

- **Cause, as far as known**: the dialog is about an APK Google has not seen before ([Google's guidance](https://developers.google.com/android/play-protect/warning-dev-guidance): "Play Protect hasn't seen this app before"). It is not about the phone: sp1's installer of record is SecondPhone itself, the updater already asks for no user action and names the source (`PACKAGE_SOURCE_OTHER`), and **Improve harmful app detection** is on. Once one phone sent the APK for a scan, the others passed; but 0.4.12 stopped on the second phone (mp1) after the first (sp2) passed without any dialog, so which phone gets it cannot be told in advance. Of 17 remote installs from 0.4.5 to 0.4.12 it came 3 times. Registering for Android developer verification (2026-12-22) did not stop it, and no Google page says it would.
- **"Harmful app" warnings on 0.5.0 (2026-12-29)**: two phones showed them, including an install over adb on a Galaxy S7 (Android 8.0). Later scans of 0.5.0 on two phones found nothing harmful, and the cause is not known. 0.6.1 removed the wrong `isAccessibilityTool` declaration. VirusTotal showed 0 of 65 engines flagging the 0.6.1 APK, and an appeal for that file (SHA-256 `6048dcde…0a468fc`) was submitted through the form below the same day. Google sends no reply, so the only sign of the result is whether a first install of 0.6.1 shows the warning.
- **So a release may stop**, on any phone that installs it, until someone taps **Scan app**. Do not answer the dialog by accessibility, and never turn Play Protect off.
- **How to avoid it (not checked yet)**: let the first install of each release happen where a person or a cable is, then update the rest remotely. Whether an install over adb also makes Google aware of the APK is not known yet; earlier adb installs never showed the dialog. Google says to make Play Protect "aware" of an app but names no way to submit one before release; its appeal form (https://support.google.com/googleplay/android-developer/contact/protectappeals) is for wrong warnings, and it says appeals do not remove the send-for-scan prompt. Whether Android developer verification (registering the package and signing key) removes the dialog is not known yet.

## Relay and old apps

The relay forwards encrypted bytes and never sees MCP, so a relay update never needs an app update. It accepts one tunnel protocol, version 1, which every release from v0.1.0 to v0.3.3 speaks. Details and the rule for a future protocol change: [relay.md](relay.md#which-app-versions-a-relay-accepts). Relay restarts drop no calls: [relay.md](relay.md#update-a-running-relay-without-dropping-calls).
