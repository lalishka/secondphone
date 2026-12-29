# Install in detail

[SecondPhone](../README.md) · [한국어](install.ko.md)

Use an arm64 phone running Android 8.0 (API 26) or newer. Android 8 requires SecondPhone 0.5.0 or later. Check the phone's clock and internet connection first so it can obtain its HTTPS certificate.

On Android 8 through 10, open Home → **Enable screenshots** and confirm on the phone. Repeat this after pausing or restarting the app. On Android 8, the system cannot lock the screen through accessibility. The `lock` action returns `unsupported`.

New installs from 0.6.0 let an AI with control operate SecondPhone itself, including removing app protections and approving other AIs. Updates keep the existing setting. Turn off **AIs use SecondPhone's screen** under **Protection & activity** to block this.

## USB (recommended)

Play Protect can also check USB installs. If it warns that the app may be harmful, stop the installation and leave Play Protect enabled.

The [Start](../README.md#install-in-3-steps) steps, in detail. With USB debugging on and the phone plugged in:

```sh
npx -y github:sweetheart-dev/secondphone#v0.6.1 setup --usb --agent claude
```

That one command:

- finds `adb`, or downloads it if your computer has none (see [About adb](#about-adb))
- downloads the APK of the release that matches its own version (`--latest` takes the latest release), checks it against `SHA256SUMS.txt` and the owner's signed `secondphone-approval.json` and checks that it is signed with the SecondPhone release certificate, then installs it (the same or a newer version on the phone is kept as it is)
- turns on every permission over USB: notifications, restricted settings, accessibility, notification access and the battery exemption, so you don't tap through Android settings
- checks that accessibility is really bound, not just switched on
- opens the app if needed, waits until the phone is live on the relay, and prints its MCP address
- registers the phone with the AI you named (`--agent`; Claude Code by default) as `secondphone`
- arms approval over the cable for 30 minutes
- prints what is ready, the next step, and where to go when stuck, plus one line while a connected AI may approve other AIs (on for a new install; [turn it off](control.md)) (`--verbose` prints every step and the setup prompt for a chat agent)

When it finishes, unplug the phone. Setup needed the cable only to install the app and switch on its permissions; from then on your AI reaches the phone through the relay, so the phone just has to stay charged and connected to the internet. After the phone restarts, unlock it once: with a PIN, pattern or password, Android starts apps such as SecondPhone again only after the first unlock following a reboot.

### Restarts without your hands

**A spare phone that only the AI uses** can go without a screen lock: Settings → Lock screen → Screen lock type → **None** or **Swipe**. SecondPhone then comes back by itself after a restart. On an Android 15 emulator it answered again 21 to 46 seconds after the restart began, with nobody touching it. With a PIN it did not come back until the PIN was entered, and then took about 4 seconds. A real phone starts up more slowly.

**Know the cost: whoever picks up the phone can open everything on it**, every signed-in account included. Do this only on a phone that stays at home and holds no main account, bank or payment app. Never do it on your main phone. SecondPhone never asks for your PIN and never stores it.

**If you keep the lock**, let the phone restart less often. On a Galaxy:

- Settings → **Battery and device care** (Device care on some phones) → Auto optimization → turn off **Auto restart when needed**, and **Restart on schedule** if it is there.
- One UI 8 and newer: Settings → Security and privacy → More security settings → **Inactivity restart** restarts a phone that stayed locked for 72 hours. It protects a lost phone. Turning it off is your choice, and we don't recommend it on a phone you carry.
- Settings → Battery and device care → Battery → Background usage limits → **Never sleeping apps**: add SecondPhone.

Menu names differ by model and version. System updates still restart the phone.

[What setup does](#what-setup-does) lists every change the command makes, and how to skip or undo each one. Run `npx -y github:sweetheart-dev/secondphone#v0.6.1 doctor` at any time to see what is working. It only reads, with one exception: where it is missing, it gives SecondPhone the permission to turn its own accessibility back on (see the table).

> **Turn on USB debugging**
>
> 1. **Developer options.** Galaxy: Settings → About phone → Software information → tap **Build number** 7 times. Pixel and most others: Settings → About phone → tap **Build number** 7 times. Enter the phone's PIN if asked.
> 2. **USB debugging.** Galaxy: Settings → **Developer options** (at the bottom of Settings) → **USB debugging**. Pixel: Settings → System → **Developer options** → **USB debugging**.
> 3. **Allow.** Plug the phone in and unlock it. In the box **Allow USB debugging?** tick **Always allow from this computer** and tap **Allow**.
>
> **Nothing found, and no box appears, though the phone charges?** The cable may charge only. Use the cable that came with the phone or another data cable, plugged straight into the computer (not a hub), and pick **File transfer** in the phone's USB notification. **"unauthorized"?** Unplug and plug in again; if no box comes, Developer options → **Revoke USB debugging authorizations**, then plug in again. `setup` prints these steps when it finds no phone.

Options:

| Option | Command | What it does |
|---|---|---|
| `--agent NAME` | `setup`, `connect` | The AI to connect: `claude`, `codex`, `agy`, `muse`, `pickle`, `chatgpt`, `duet`. Repeat it or use commas |
| `--wifi` | `setup` | Pairs over Wi-Fi with a QR code instead of a USB cable. See [Wi-Fi](#advanced-wi-fi-instead-of-a-cable) |
| `--verbose` | `setup`, `connect` | Prints every step, the prompts and the saved scripts |
| `--dry-run` | `setup` | Lists what setup would do. Changes nothing on the phone or the computer: no download, no QR code, no pairing |
| `--no-claude` | `setup` | Skips Claude Code registration: the `claude` command is not run and nothing is written to Claude Code. **Use it if Claude Code is not installed**, otherwise setup stops with an error at that last step |
| `--apk FILE` | `setup` | Installs a local APK instead of downloading. A `SHA256SUMS.txt` next to it is checked if present. The file must be signed with the SecondPhone release certificate; an APK you built and signed yourself is refused, so install that one with `adb install` |
| `--fix` | `setup` | If accessibility does not bind, stops a known automation helper (mobile-mcp, `uiautomator`) that is holding it back. When more than one runs, it names them and stops none. See [Know the risks](../README.md#know-the-risks) |
| `--fast` | `setup` | Sets the three Android animation scales to 0 |
| `--serial SERIAL` | `setup`, `doctor`, `resume` | Picks a phone when several are connected. With `--wifi`, give the phone's hardware serial: setup then accepts the QR scan from that phone only |
| `--url URL` | both | Supplies the MCP address when it can no longer be read from the phone's log |
| `--json` | `setup`, `doctor`, `resume` | Prints machine-readable output |

## Advanced: Wi-Fi instead of a cable

Use this only when there is no cable. It needs **Android 11 or newer**, and the phone and the computer on the same Wi-Fi network. It installs with adb like the USB way; whether Play Protect lets an install over wireless debugging through has not been checked on a phone yet. If the phone shows **App blocked to protect your device**, use a cable.

1. On the phone, open Settings → Developer options and turn on **Wireless debugging**. (Developer options appear after you tap **Build number** 7 times, as in the note above.)
2. On the computer, run:

   ```sh
   npx -y github:sweetheart-dev/secondphone#v0.6.1 setup --wifi --agent claude
   ```

3. A QR code appears in the terminal. On the phone, tap **Wireless debugging** → **Pair device with QR code** and scan it.

Setup then continues as over USB, but over Wi-Fi. Approve with the code from **Connect a new AI** or a tap on the phone. Every other option works with `--wifi`.

- The QR code holds a one-time random name and password. They are made fresh on each run and are never printed as text.
- Setup pairs only with the phone that scanned this QR code, and connects only to that phone. Other phones on the network and devices already connected to `adb` are left alone. Pairing adds this computer to the phone's paired devices; to undo it, choose **Forget** under Wireless debugging.
- Setup does not turn on Developer options, Wireless debugging or Wi-Fi for you. Those stay your choice.
- When setup has finished you can turn **Wireless debugging** off again. It was needed only for setup; the phone is reached through the relay and has to stay charged and connected to the internet.
- If no phone is found within two minutes, check that both devices are on the same network. Guest and office networks often block device discovery (mDNS); use USB there.

## About adb

`adb` is Google's tool for talking to an Android phone from a computer. If `adb` is already on your `PATH`, setup uses it and changes nothing.

If it is not, `setup` downloads the official [Android Platform-Tools](https://developer.android.com/tools/releases/platform-tools) for macOS or Linux (x86_64) from `dl.google.com` and unpacks it into `~/.secondphone/platform-tools/`. Before unpacking, it checks the file against the size and SHA-1 digest in Google's own SDK repository list. SHA-1 is the only digest Google publishes for this file, so that is what is checked; the download itself uses HTTPS. Your `PATH` is not changed, nothing else is installed, and Homebrew is not needed. Later runs reuse the checked copy. To remove it, delete `~/.secondphone`.

`doctor` shows which `adb` is in use. It never downloads; if there is no `adb` at all, it tells you to run `setup`.

## What setup does

`setup --dry-run` prints the plan for your phone and changes nothing. This is the full list.

| Step | What happens | Skip or undo |
|---|---|---|
| Running `npx github:sweetheart-dev/secondphone#v0.6.1` | npm fetches this repository at the tag in the command and one dependency (`qrcode-terminal`, exactly 0.12.0) into its cache, and runs the code as your user. Nothing is installed globally. A tag is a name the repository owner can move; a commit hash in place of the tag pins the exact code | Read `bin/` and `lib/` first, or start with `setup --dry-run` |
| `adb` | An `adb` on your `PATH` is used as it is. If there is none, the official Android Platform-Tools are downloaded from `dl.google.com` into `~/.secondphone/` after a size and SHA-1 check. See [About adb](#about-adb) | Install `adb` yourself. Delete `~/.secondphone` |
| The app | Setup asks GitHub for the release of its own version (or the latest with `--latest`), downloads the APK, `SHA256SUMS.txt` and `secondphone-approval.json`, and installs only if the owner’s approval is valid, the SHA-256 matches **and** the APK is signed with the SecondPhone release certificate (SHA-256 `e87b2d11…2290c923`, in full in [docs/security.md](security.md)). Android 8 also needs a verified APK v2 signature. An installed copy of the same or a newer version is kept | `--apk FILE` for a file you downloaded. Uninstall the app |
| Reading the phone | Android version, CPU type, the app's package state, the accessibility and notification settings, the process list, the notification list (only SecondPhone's own entry is used) and SecondPhone's own log lines. Apart from the MCP address (below), none of it is stored or sent | — |
| Permissions, over `adb` | Only the missing ones are switched on: the notification permission and **Allow restricted settings** (Android 13+), SecondPhone as an accessibility service (services already enabled are kept), notification access, and the battery-optimization exemption. A **Restricted** battery setting is lifted, and on Android 12+ **Pause app activity if unused** is switched off for SecondPhone. Each is read back to confirm | Switch them off in Android settings, or uninstall the app |
| Turning accessibility back on, over `adb` | Setup, `doctor` and `update` run `pm grant dev.sweetheart.secondphone android.permission.WRITE_SECURE_SETTINGS` (0.4.12 and newer). Android lets an app with it change protected settings; SecondPhone uses it only to turn its own accessibility service back on when Android turned it off, never when you did. [What it can and cannot do](security.md#turning-accessibility-back-on). Some phones refuse it: Xiaomi needs **USB debugging (Security settings)** in Developer options; everything else works without it | `adb shell pm revoke dev.sweetheart.secondphone android.permission.WRITE_SECURE_SETTINGS`. The next setup, `doctor` or `update` over the cable gives it again |
| Starting the app | If the phone is not live yet, setup opens SecondPhone, waits for the relay, and requests `/health` at the phone's own address | — |
| A file on the computer | The phone's MCP address is saved in `~/.config/secondphone/devices/`. It holds no token or code | Delete the file |
| Claude Code | Setup runs `claude mcp add --transport http secondphone <MCP URL> -s user`, which adds one entry to your Claude Code user settings. An identical entry is left as it is. An entry that holds another phone is never overwritten: setup asks for another name, or uses `secondphone-2` (then `-3`, …) when no one is at the terminal, and prints the name. `--name` picks it yourself | `--no-claude`. To undo: `claude mcp remove <name> -s user` |
| Approval over USB | Without `--wifi`, setup arms the phone over adb for this computer's browser (it opens a short page there) and leaves `secondphone approve` running for up to 30 minutes. When you press **Approve on the phone instead** on the consent page in that browser, it approves that one request over the cable; a request from anywhere else is never approved this way. Its outcome is written to `~/.secondphone/usb-approval.log` | Unplug the cable, or press Pause on the phone |
| `--wifi` (optional) | This computer is paired with the phone's Wireless debugging | **Forget** under Wireless debugging |
| `--fast` (optional) | The three Android animation scales are set to 0 | Set them back to 1x in Developer options |
| `--fix` (optional) | If accessibility does not bind, the known automation helper holding it back is stopped on the phone | Leave the option out |

Setup does not turn on Developer options or debugging, change your `PATH`, uninstall anything or clear app data.

**Pairing stays yours.** Registering the address with Claude Code gives it no access. Every assistant, Claude Code included, has to be approved by you: on the consent page, with the cable in (USB), or with a code or a tap on the phone. See [Connect your AI](agents/README.md).

## Advanced: no computer (not recommended)

> **Google Play Protect blocks this on most phones with Google Play, Galaxy included.** It stops installing, from a browser, messaging app or file manager, an app that asks for accessibility or notification access, and shows **App blocked to protect your device** with only **OK** ([Google's developer guidance](https://developers.google.com/android/play-protect/warning-dev-guidance), [enhanced fraud protection](https://security.googleblog.com/2024/02/piloting-new-ways-to-protect-Android-users-from%20financial-fraud.html), now in 185 markets per [Google, 2025](https://blog.google/security/keeping-google-play-android-app-ecosystem-safe-2025/)). Installing over USB is not blocked. Use this option only on a phone without Play Protect.

No Developer options and no USB debugging. Every permission SecondPhone needs has its own screen in Android settings, and the app opens each one for you.

0. **Samsung phones:** if **Settings → Security and privacy → Auto Blocker** is on, it blocks apps installed from a file. Turn it off for the install; you can turn it back on afterwards.
1. On the phone, open **[sweetheart-dev.github.io/secondphone/get](https://sweetheart-dev.github.io/secondphone/get/)**, or scan this QR code. Tap **Download the latest APK** there; it comes from [GitHub Releases](https://github.com/sweetheart-dev/secondphone/releases/latest). Install it; Android asks you to allow your browser to install apps.

   <a href="https://sweetheart-dev.github.io/secondphone/get/"><img src="images/get-qr.png" width="120" alt="QR code: sweetheart-dev.github.io/secondphone/get"></a>

2. Open SecondPhone. The **Finish setup** screen lists five items: **Notifications**, **Accessibility service**, **Notification access**, **Battery optimization** and **Relay connection**. Tap the button on each of the first four and switch the setting on. The relay connects by itself.
3. On Android 13 or newer, Android blocks accessibility and notification access for apps installed from a file. Tap **Open App Info**, then the **⋮** menu at the top right, then **Allow restricted settings**, and go back to step 2.
4. Wait for the Home tab to show **Live · Relay**. The first certificate can take a minute. The **MCP URL** and the **Connect a new AI** button appear below it.

Android does not let any app grant itself these permissions, so without a computer they must be turned on once by hand.

Only these need a computer with `adb`: the `--fast` option (animation scales are in Developer options), the `doctor` diagnosis of what keeps the accessibility service from connecting, and `secondphone resume` (on the phone, tap **Resume** instead). Every phone tool works the same without them.

## Verify your download

Every official APK is built and signed by [GitHub Actions](../.github/workflows/release.yml) from a tagged commit, never on a personal computer. Its signing certificate never changes:

```
SHA-256  E8:7B:2D:11:D3:71:19:35:31:18:EC:86:B1:F1:5B:22:DD:37:23:69:69:FA:54:85:94:AF:20:81:22:90:C9:23
```

- **On the phone:** Android installs an update only if it has the same signer, and the app updates itself only from a release with this certificate. [AppVerifier](https://github.com/soupslurpr/AppVerifier) shows the certificate of an installed app.
- **On a computer:** `apksigner verify --print-certs secondphone.apk` prints the same digest. `sha256sum -c SHA256SUMS.txt --ignore-missing` checks the file against its release. `gh attestation verify secondphone.apk -R sweetheart-dev/secondphone` checks GitHub's build provenance: which workflow, commit and tag produced the file (releases after v0.2.1).
- Install SecondPhone only from GitHub Releases or the address above. An APK sent in a chat or found on a mirror may not be ours, and an app with accessibility access can read and tap everything on screen.

## Updates

`setup` turns on **Automatic** updates (Settings → **Updates**). A new version installs only when the release signature (CI) and the maintainer's separate approval both check out, from a day after the approval, while the phone is idle or charging, and never in the middle of an agent's task. A notification then says what changed.

- **Why automatic:** the phone is reachable through the relay, so a security fix should not wait for someone to remember it.
- **Turn it off:** Settings → **Updates** → **Off**, or `secondphone update --mode off` over the cable. **Tell me, I tap Update** is the middle way.
- `secondphone update --check` shows what is out; `secondphone update` installs it now over the cable. How the two keys work: [docs/updates.md](updates.md).

To track it with an update manager instead, add `https://github.com/sweetheart-dev/secondphone` to [Obtainium](https://github.com/ImranR98/Obtainium). It is not on Google Play: Play does not allow apps that use the accessibility service to act on their own. F-Droid and IzzyOnDroid status is in [docs/distribution.md](distribution.md).
