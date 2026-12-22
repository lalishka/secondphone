<div align="center">

<img src="docs/brand/secondphone-logo-rounded.png" width="140" alt="SecondPhone logo: a smiling phone whose face spells 2nd">

# SecondPhone

**Give your AI a second phone.**
Your AI sees and uses an Android phone you choose: open apps, read the screen, tap, type, reply.

No root. No PC left running. No Tailscale account.

[한국어](README.ko.md) · [Start](#start-usb-in-5-minutes) · [Connect other AIs](#connect-your-ai) · [Several phones](#several-phones-the-first-phone-is-the-hub) · [Know the risks](#know-the-risks) · [Stay in control](#stay-in-control)

</div>

---

## Start: USB in 5 minutes

You need an Android 9+ phone, a USB data cable, and a Mac or Linux computer with [Node.js](https://nodejs.org) 20+.

1. **Developer options.** Settings → About phone (Galaxy: → Software information) → tap **Build number** 7 times.
2. **USB debugging.** Settings → **Developer options** (Pixel: under System) → **USB debugging** on.
3. **Plug in and allow.** Unlock the phone, tick **Always allow from this computer**, tap **Allow**.
4. **Run:**

   ```sh
   npx -y github:sweetheart-dev/secondphone#v0.4.6 setup --usb --agent claude
   ```

   For another AI use `codex`, `agy`, `muse`, `pickle`, `chatgpt` or `duet`.
5. **Approve.** In Claude Code type `/reload-plugins`, then `/mcp` → **secondphone** → **Authenticate**. (Not listed? Open a new session.) On the page that opens, press **Approve on the phone instead**: the cable approves it. Keep the cable in until then (30 minutes).
6. **Try it:** "Open the Calculator and compute 321 × 654."

Stuck? `npx -y github:sweetheart-dev/secondphone#v0.4.6 doctor` (read-only). Phone not found though it charges: use a data cable straight into the computer and pick **File transfer** on the phone.

Or give your AI this repository's link and say "set this up": it follows [AGENTS.md](AGENTS.md).

<img src="docs/images/setup-flow.jpg" width="420" alt="SecondPhone setup flow: plug the phone in by USB; pick the relay; the phone gets an MCP address; pick the AI; approve once; the AI uses the phone">

## What it does

Install one app on an Android phone. SecondPhone gives that phone its own HTTPS address that speaks [MCP](https://modelcontextprotocol.io), so an assistant that supports remote MCP servers with OAuth can use it:

- **Claude Code** (the setup command registers the phone for you)
- chat agents such as **Meta Muse** or **Pickle**, through a connector or a pasted setup prompt
- any other client that connects to a remote MCP server

Ask your assistant things like:

> "Open KakaoTalk and send 'running 10 minutes late' to my self-chat."
> "What notifications did I miss? Reply 'thanks' to the last one."
> "Open the Calculator and compute 321 × 654."

The phone runs on Wi-Fi or mobile data by itself. Your laptop can be off.

## How it works

![How SecondPhone keeps your phone private](docs/images/how-it-works.png)

1. **The phone dials out first.** It opens a connection to a small relay server. No router settings, no port forwarding, no VPN account.
2. **Your AI sends a sealed request.** It goes to the phone's own address, `https://<phone-id>.sp.log8.kr`.
3. **Only the phone can open it.** The phone gets its own HTTPS certificate (Let's Encrypt, with ZeroSSL as a fallback). The private key never leaves the phone, so the relay passes along locked boxes it cannot read.

The relay routes by the name on the envelope (TLS SNI) and never decrypts phone traffic. You can run your own relay with one binary. See [Self-host the relay](#self-host-the-relay).

## Which phone?

Any **arm64 Android phone running Android 9 or newer** that you own or are authorized to use. Which one is your choice.

- **We recommend a spare or dedicated phone.** The fewer accounts and the less personal data on the phone, the less a connected assistant can see or do. A factory-reset spare is the simplest case.
- **Your everyday phone works too.** Read [Know the risks](#know-the-risks) first, and put the apps you want kept out of reach under **Protected apps** (see [Stay in control](#stay-in-control)).
- **Nothing is bypassed or hidden.** SecondPhone uses the permissions Android shows you, and the setup command can switch them on only after you turn on USB or wireless debugging and tap **Allow** on the phone. It does not unlock the phone or get around another app's protections. While it is serving, Android shows its notification, and **Recent activity** lists what each assistant did.

## Install in detail

### USB (recommended)

The [Start](#start-usb-in-5-minutes) steps, in detail. With USB debugging on and the phone plugged in:

```sh
npx -y github:sweetheart-dev/secondphone#v0.4.6 setup --usb --agent claude
```

That one command:

- finds `adb`, or downloads it if your computer has none (see [About adb](#about-adb))
- downloads the APK of the release that matches its own version (`#v0.4.6` installs 0.4.6; `--latest` takes the latest release), checks it against the release's `SHA256SUMS.txt` and checks that it is signed with the SecondPhone release certificate, then installs it (the same or a newer version on the phone is kept as it is)
- turns on every permission over USB: notifications, restricted settings, accessibility, notification access and the battery exemption, so you don't tap through Android settings
- checks that accessibility is really bound, not just switched on
- opens the app if needed, waits until the phone is live on the relay, and prints its MCP address
- registers the phone with the AI you named (`--agent`; Claude Code by default) as `secondphone`
- arms approval over the cable for 30 minutes
- prints three lines: what is ready, the next step, and where to go when stuck (`--verbose` prints every step and the setup prompt for a chat agent)

When it finishes, unplug the phone. Setup needed the cable only to install the app and switch on its permissions; from then on your AI reaches the phone through the relay, so the phone just has to stay charged and connected to the internet. After the phone restarts, unlock it once: Android starts apps such as SecondPhone again only after the first unlock following a reboot. How long it then takes to come back has not been measured yet.

[What setup does](#what-setup-does) lists every change the command makes, and how to skip or undo each one. Run `npx -y github:sweetheart-dev/secondphone#v0.4.6 doctor` at any time to see what is working. It only reads; it changes nothing.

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
| `--fix` | `setup` | If accessibility does not bind, stops a known automation helper (mobile-mcp, `uiautomator`) that is holding it back. See [Know the risks](#know-the-risks) |
| `--fast` | `setup` | Sets the three Android animation scales to 0 |
| `--serial SERIAL` | `setup`, `doctor`, `resume` | Picks a phone when several are connected. With `--wifi`, give the phone's hardware serial: setup then accepts the QR scan from that phone only |
| `--url URL` | both | Supplies the MCP address when it can no longer be read from the phone's log |
| `--json` | `setup`, `doctor`, `resume` | Prints machine-readable output |

### Advanced: Wi-Fi instead of a cable

Use this only when there is no cable. It needs **Android 11 or newer**, and the phone and the computer on the same Wi-Fi network. It installs with adb like the USB way; whether Play Protect lets an install over wireless debugging through has not been checked on a phone yet. If the phone shows **App blocked to protect your device**, use a cable.

1. On the phone, open Settings → Developer options and turn on **Wireless debugging**. (Developer options appear after you tap **Build number** 7 times, as in the note above.)
2. On the computer, run:

   ```sh
   npx -y github:sweetheart-dev/secondphone#v0.4.6 setup --wifi --agent claude
   ```

3. A QR code appears in the terminal. On the phone, tap **Wireless debugging** → **Pair device with QR code** and scan it.

Setup then continues as over USB, but over Wi-Fi. Approve with the code from **Connect a new AI** or a tap on the phone. Every other option works with `--wifi`.

- The QR code holds a one-time random name and password. They are made fresh on each run and are never printed as text.
- Setup pairs only with the phone that scanned this QR code, and connects only to that phone. Other phones on the network and devices already connected to `adb` are left alone. Pairing adds this computer to the phone's paired devices; to undo it, choose **Forget** under Wireless debugging.
- Setup does not turn on Developer options, Wireless debugging or Wi-Fi for you. Those stay your choice.
- When setup has finished you can turn **Wireless debugging** off again. It was needed only for setup; the phone is reached through the relay and has to stay charged and connected to the internet.
- If no phone is found within two minutes, check that both devices are on the same network. Guest and office networks often block device discovery (mDNS); use USB there.

### About adb

`adb` is Google's tool for talking to an Android phone from a computer. If `adb` is already on your `PATH`, setup uses it and changes nothing.

If it is not, `setup` downloads the official [Android Platform-Tools](https://developer.android.com/tools/releases/platform-tools) for macOS or Linux (x86_64) from `dl.google.com` and unpacks it into `~/.secondphone/platform-tools/`. Before unpacking, it checks the file against the size and SHA-1 digest in Google's own SDK repository list. SHA-1 is the only digest Google publishes for this file, so that is what is checked; the download itself uses HTTPS. Your `PATH` is not changed, nothing else is installed, and Homebrew is not needed. Later runs reuse the checked copy. To remove it, delete `~/.secondphone`.

`doctor` shows which `adb` is in use. It never downloads; if there is no `adb` at all, it tells you to run `setup`.

### What setup does

`setup --dry-run` prints the plan for your phone and changes nothing. This is the full list.

| Step | What happens | Skip or undo |
|---|---|---|
| Running `npx github:sweetheart-dev/secondphone#v0.4.6` | npm fetches this repository at the tag `v0.4.6` and one dependency (`qrcode-terminal`, exactly 0.12.0) into its cache, and runs the code as your user. Nothing is installed globally. A tag is a name the repository owner can move; a commit hash in place of the tag pins the exact code | Read `bin/` and `lib/` first, or start with `setup --dry-run` |
| `adb` | An `adb` on your `PATH` is used as it is. If there is none, the official Android Platform-Tools are downloaded from `dl.google.com` into `~/.secondphone/` after a size and SHA-1 check. See [About adb](#about-adb) | Install `adb` yourself. Delete `~/.secondphone` |
| The app | Setup asks GitHub for the release of its own version (or the latest with `--latest`), downloads the APK and `SHA256SUMS.txt`, and installs only if the SHA-256 matches **and** the APK is signed with the SecondPhone release certificate (SHA-256 `e87b2d11…2290c923`, in full in [docs/security.md](docs/security.md)). An installed copy of the same or a newer version is kept | `--apk FILE` for a file you downloaded. Uninstall the app |
| Reading the phone | Android version, CPU type, the app's package state, the accessibility and notification settings, the process list, the notification list (only SecondPhone's own entry is used) and SecondPhone's own log lines. Apart from the MCP address (below), none of it is stored or sent | — |
| Permissions, over `adb` | Only the missing ones are switched on: the notification permission and **Allow restricted settings** (Android 13+), SecondPhone as an accessibility service (services already enabled are kept), notification access, and the battery-optimization exemption. Each is read back to confirm | Switch them off in Android settings, or uninstall the app |
| Starting the app | If the phone is not live yet, setup opens SecondPhone, waits for the relay, and requests `/health` at the phone's own address | — |
| A file on the computer | The phone's MCP address is saved in `~/.config/secondphone/devices/`. It holds no token or code | Delete the file |
| Claude Code | Setup runs `claude mcp add --transport http secondphone <MCP URL> -s user`, which adds one entry to your Claude Code user settings. An identical entry is left as it is. An entry that holds another phone is never overwritten: setup asks for another name, or uses `secondphone-2` (then `-3`, …) when no one is at the terminal, and prints the name. `--name` picks it yourself | `--no-claude`. To undo: `claude mcp remove <name> -s user` |
| Approval over USB | Without `--wifi`, setup arms the phone over adb for this computer's browser (it opens a short page there) and leaves `secondphone approve` running for up to 30 minutes. When you press **Approve on the phone instead** on the consent page in that browser, it approves that one request over the cable; a request from anywhere else is never approved this way. Its outcome is written to `~/.secondphone/usb-approval.log` | Unplug the cable, or press Pause on the phone |
| `--wifi` (optional) | This computer is paired with the phone's Wireless debugging | **Forget** under Wireless debugging |
| `--fast` (optional) | The three Android animation scales are set to 0 | Set them back to 1x in Developer options |
| `--fix` (optional) | If accessibility does not bind, the known automation helper holding it back is stopped on the phone | Leave the option out |

Setup does not turn on Developer options or debugging, change your `PATH`, uninstall anything or clear app data.

**Pairing stays yours.** Registering the address with Claude Code gives it no access. Every assistant, Claude Code included, has to be approved by you: on the consent page, with the cable in (USB), or with a code or a tap on the phone. See [Connect your AI](#connect-your-ai).

### Advanced: no computer (not recommended)

> **Google Play Protect blocks this on most phones with Google Play, Galaxy included.** It stops installing, from a browser, messaging app or file manager, an app that asks for accessibility or notification access, and shows **App blocked to protect your device** with only **OK** ([Google's developer guidance](https://developers.google.com/android/play-protect/warning-dev-guidance), [enhanced fraud protection](https://security.googleblog.com/2024/02/piloting-new-ways-to-protect-Android-users-from%20financial-fraud.html), now in 185 markets per [Google, 2025](https://blog.google/security/keeping-google-play-android-app-ecosystem-safe-2025/)). Installing over USB is not blocked. Use this option only on a phone without Play Protect.

No Developer options and no USB debugging. Every permission SecondPhone needs has its own screen in Android settings, and the app opens each one for you.

0. **Samsung phones:** if **Settings → Security and privacy → Auto Blocker** is on, it blocks apps installed from a file. Turn it off for the install; you can turn it back on afterwards.
1. On the phone, open **[sweetheart-dev.github.io/secondphone/get](https://sweetheart-dev.github.io/secondphone/get/)**, or scan this QR code. It downloads the latest APK from [GitHub Releases](https://github.com/sweetheart-dev/secondphone/releases/latest). Install it; Android asks you to allow your browser to install apps.

   <a href="https://sweetheart-dev.github.io/secondphone/get/"><img src="docs/images/get-qr.png" width="120" alt="QR code: sweetheart-dev.github.io/secondphone/get"></a>

2. Open SecondPhone. The **Finish setup** screen lists five items: **Notifications**, **Accessibility service**, **Notification access**, **Battery optimization** and **Relay connection**. Tap the button on each of the first four and switch the setting on. The relay connects by itself.
3. On Android 13 or newer, Android blocks accessibility and notification access for apps installed from a file. Tap **Open App Info**, then the **⋮** menu at the top right, then **Allow restricted settings**, and go back to step 2.
4. Wait for the Home tab to show **Live · Relay**. The first certificate can take a minute. The **MCP URL** and the **Connect a new AI** button appear below it.

Android does not let any app grant itself these permissions, so without a computer they must be turned on once by hand.

Only these need a computer with `adb`: the `--fast` option (animation scales are in Developer options), the `doctor` diagnosis of what keeps the accessibility service from connecting, and `secondphone resume` (on the phone, tap **Resume** instead). Every phone tool works the same without them.

### Verify your download

Every official APK is built and signed by [GitHub Actions](.github/workflows/release.yml) from a tagged commit, never on a personal computer. Its signing certificate never changes:

```
SHA-256  E8:7B:2D:11:D3:71:19:35:31:18:EC:86:B1:F1:5B:22:DD:37:23:69:69:FA:54:85:94:AF:20:81:22:90:C9:23
```

- **On the phone:** Android installs an update only if it has the same signer, and the app updates itself only from a release with this certificate. [AppVerifier](https://github.com/soupslurpr/AppVerifier) shows the certificate of an installed app.
- **On a computer:** `apksigner verify --print-certs secondphone.apk` prints the same digest. `sha256sum -c SHA256SUMS.txt --ignore-missing` checks the file against its release. `gh attestation verify secondphone.apk -R sweetheart-dev/secondphone` checks GitHub's build provenance: which workflow, commit and tag produced the file (releases after v0.2.1).
- Install SecondPhone only from GitHub Releases or the address above. An APK sent in a chat or found on a mirror may not be ours, and an app with accessibility access can read and tap everything on screen.

### Updates

`setup` turns on **Automatic** updates (Settings → **Updates**). A new version installs only when the release signature (CI) and the maintainer's separate approval both check out, a day after it is out, while the phone is idle or charging, and never in the middle of an agent's task. A notification then says what changed.

- **Why automatic:** the phone is reachable through the relay, so a security fix should not wait for someone to remember it.
- **Turn it off:** Settings → **Updates** → **Off**, or `secondphone update --mode off` over the cable. **Tell me, I tap Update** is the middle way.
- `secondphone update --check` shows what is out; `secondphone update` installs it now over the cable. How the two keys work: [docs/updates.md](docs/updates.md).

To track it with an update manager instead, add `https://github.com/sweetheart-dev/secondphone` to [Obtainium](https://github.com/ImranR98/Obtainium). It is not on Google Play: Play does not allow apps that use the accessibility service to act on their own. F-Droid and IzzyOnDroid status is in [docs/distribution.md](docs/distribution.md).

## Connect your AI

The Home tab shows your phone's **MCP URL**: `https://<phone-id>.sp.log8.kr/mcp`.

| Assistant | How |
|---|---|
| **Claude Code** | `setup` registers it. To do it by hand: `secondphone connect --agent claude --url <MCP URL>`. Then type `/reload-plugins` in the open Claude Code session (a server added while a session is open does not show in it until then) and run `/mcp` → **secondphone** → **Authenticate**. If it is still not listed, open a new session. Check the entry with `claude mcp get secondphone`. A second phone gets its own name, such as `secondphone-2`; the command prints it |
| **Codex**, **agy** | `--agent codex` or `--agent agy` registers it. Codex: `codex mcp login secondphone`, then a new session. agy: a new session |
| **An assistant with custom connectors** (Meta Muse and others) | Add a remote MCP connector with the MCP URL and approve it on the consent page. The connector belongs to your account, so you can then chat from any device, for example Muse on the web at muse.ai, and the phone does the work |
| **A chat agent** (Pickle and others) | On the Home tab tap **Copy setup prompt** and paste it into the chat. `setup` prints the same kind of prompt. The agent connects and shows you a link to approve |

Every new connection opens a consent page in a browser, and that page asks for a **pairing code**. To get one, tap **Connect a new AI** on the phone's Home tab. The code is shown for 10 minutes and works only during that time; outside it, nobody can pair, even with the address. Instead of the code you can press **Approve on the phone instead** and tap, on the phone, the number the page shows.

**Over USB, approval is automatic too.** `setup --usb` arms approval over the cable for 30 minutes, for this computer's browser: a short page opens in it. Press **Approve on the phone instead** on the consent page in the same browser and the command approves that one request over adb, with no code and no tap on the phone. Keep the cable in until then; `secondphone approve` arms it again. Only the adb shell can do this, never a remote AI ([security model](docs/security.md#approval-over-usb)).

- If the code expired or the app was restarted, tap **Connect a new AI** again for a new one.
- After 10 wrong codes pairing locks until you unlock it on the phone.
- Assistants that are already connected stay connected through all of this.
- When a script approval or an owner sign-in page asks for a code, use the same button.

## Several phones: the first phone is the hub

Each AI keeps one connection, to the first phone (the hub). The hub reaches the others through the relay.

| Phones | What setup does |
| --- | --- |
| One | Connects it to your AI as `secondphone` |
| Two or more | Plug in the new phone and the hub together: setup asks "Tie this phone to the hub?" (yes by default) and names it `sp2`, `sp3`, … or `--name`. No new connection to approve |
| On its own | `setup --no-hub --name sp2`: its own entry, `secondphone-sp2` |

- **The hub is a phone that is always on:** a spare phone, charged and online. Call it `sp1`; more spare phones `sp2`, …
- **Do not use your main phone as the hub.** Add it behind the hub as `mp1`.

![Several phones through the first one](docs/images/phone-hub.jpg)

```sh
npx -y github:sweetheart-dev/secondphone#v0.4.6 hub add --serial <phone> --hub-serial <hub> --name mp1
```

- Plug in both phones once. The phone pins the hub's key over the cable; no approval afterwards.
- `device` left out = the hub. `device: "mp1"` = mp1. Exact names only, no wildcard. `phone_list` shows the names.
- The phone logs each call as "Muse via sp1". `phone_resume` never goes through a hub.
- Only while you are around: on that phone, Home → **Access & Protection** → **Hub calls: 1 hour after opening**. Then it takes hub calls only for an hour after you open SecondPhone; switching it on opens the first hour. Off by default. It does nothing on the hub itself.
- Pause on the hub stops the phones behind it too.
- Cut it off on the phone: Connected clients → "sp1 (hub)" → Revoke.
- Linked with 0.3.4 or 0.3.5? Run `hub add` again so the phone knows its own name.
- Another name: `secondphone rename sp2 kitchen` with the phone and the hub plugged in (0.4.1 or newer). Keys and approvals stay.

## Know the risks

Read this once before you connect an assistant.

- **What the permissions allow.** The accessibility service can read what is on the screen and tap, type and swipe in any app. Notification access can read notifications and answer them. That is how SecondPhone works, and it is everything an approved assistant works with.
- **What a connected assistant can do.** An assistant you approve with control can see and change app state and send messages from the accounts signed in on the phone, in every app you have not protected. A read-only approval lets it look but not act. Text on the screen or in a notification can try to give the assistant instructions.
- **App terms and responsibility.** Some apps' terms restrict automated use. What an assistant does on the phone is done from your accounts, and following each app's terms is up to you.
- **KakaoTalk recipe.** `kakao_share_send` is built into the app (0.4.6) and sends from your account: one text to one friend or chat whose name matches exactly, or to yourself, through KakaoTalk's share screen. It is on by default; switch it off in the app (Settings → Scripts). If a result is unclear, it does not send again.
- **Only the protected list blocks apps.** Since 0.4.6 an assistant with control can open any app that is not under **Protected apps**, including calls, settings, alarms and install screens, and scripts run without asking. A new install starts with the payment, bank and securities apps SecondPhone knows on that list.
- **Passwords and the clipboard.** An assistant with control can type into password fields and read the clipboard, a copied password too. Those values go only to that assistant: SecondPhone never writes them to Recent activity or its logs.
- **Other automation tools.** Android cannot run SecondPhone's accessibility service while another tool holds UiAutomation, as a mobile-mcp helper or `uiautomator` does while it runs. Tools that do not hold it are unaffected. `doctor` shows whether one is holding it; you decide which tool to stop.
- **The relay.** The relay cannot read requests, screens, messages, tokens or pairing codes. Its operator can see IP addresses, the phone's hostname and the timing and size of traffic, can drop connections, and controls the domain the phone's name lives under. [docs/security.md](docs/security.md) states exactly where that trust ends; to avoid it, [self-host the relay](#self-host-the-relay).
- **How to stop.** An assistant with control access can resume after **Pause**. To block it completely, use **Revoke** in the app. **Revoke All** disconnects every assistant. For details, see [Stay in control](#stay-in-control).

## Stay in control

Everything here is on the phone, in the SecondPhone app.

| You want to | Where |
|---|---|
| Pause control and webhooks | Tap **Pause** on Home or press and hold the control indicator at the top of the screen. A single tap on the indicator does nothing |
| Disconnect one assistant | Home → **Access & Protection** → **Connected clients** → **Revoke** next to it |
| Disconnect everything | Home → **Access & Protection** → **Connected clients** → **Revoke All** |
| Keep the AI out of an app | Home → **Access & Protection** → switch on **Protect sensitive apps**, then **Protected apps** → **Change** and pick the apps |
| See what an assistant did | Home → **Access & Protection** → **Recent activity** → **View** |
| Show when an assistant is in control | Home → **Access & Protection** → **Control indicator** |
| Switch a script or recipe off | Settings → **Scripts** → tap it → **Disable** |
| Use another relay | Settings → **Network** → **Relay address (host:port)** → **Save & Restart** |
| Update the app | Settings → **Updates** |

Protected apps are only the ones you select; nothing is protected until you pick it. A protected app is not opened, read, captured or touched, and its notifications are neither listed nor answered.

Resume on the phone, or with `secondphone resume [--serial SERIAL]` over adb. An assistant cannot resume it unless you switch on **Resume by an AI** on the phone (off by default); then one with control access can call `phone_resume`. Resuming restores access for all connected assistants. The phone shows a notification and records the activity.

While paused, `setup` stops and asks you to resume first, and `doctor` reports **Paused**.

Uninstalling SecondPhone or clearing its data ends all access and starts over. The phone's address comes from a key kept in the app's storage, so a later install gets a new address and every assistant has to be connected again. To stop for a while, use **Pause**.

## Speed

These numbers are an earlier baseline measured with DroidPod, the app SecondPhone is built on, before the relay transport. They are **not a SecondPhone benchmark**. The task was sending a KakaoTalk message to a self-chat on a Galaxy S24+:

| Assistant | Time | Why |
|---|---|---|
| Meta Muse | **27.7 s** | sent one script with 18 steps |
| Pickle | **121.3 s** | 13 separate tool calls |

The earlier baseline measured the full request-to-message interval. Before adding the current KakaoTalk restrictions, we measured the same task using SecondPhone's saved `kakao_send` recipe, on the same model of phone with KakaoTalk 26.11.0 and Wi-Fi. These are historical measurements.

| SecondPhone measurement | Time | Conditions |
|---|---:|---|
| Saved recipe alone | **4.24 s** | Server execution time, one run on the phone |
| Muse, prompt to message | **46.8–111.7 s** | Five successful sends in seven trials with one-time site permissions, including repeated approvals |
| Muse, prompt to message | **10.45 s** | One successful trial after Muse remembered site permission, no additional approval prompt |

Remembering site permission covers `log8.kr` and its subdomains in Muse. These are individual measurements on one phone; results vary by assistant, permissions and network. See [the detailed measurements](docs/benchmarks.md), including the two unsuccessful trials and the timing interval for one send.

### What was checked on SecondPhone v0.1.0

One run on one Galaxy S24+, through the public relay, with Meta Muse. Times include the one-time approval steps, so they are not comparable with the table above.

| Step | Time |
|---|---|
| `phone_status` after connecting | 48.6 s |
| Calculator, 321 × 654 (the phone showed 209,934) | 75.2 s |

## Security

What an approved assistant can do, and what to weigh before you connect one, is in [Know the risks](#know-the-risks). What stands between the internet and the phone:

- **End-to-end TLS.** TLS ends on the phone. The relay forwards encrypted bytes and does not hold the certificate key.
- **Pairing on the phone.** New clients need a code that the phone shows for 10 minutes after you tap **Connect a new AI**, and can be approved as read-only or with control.
- **Pause, revoke, protect.** See [Stay in control](#stay-in-control).
- **A checked install.** The setup command installs only an APK that matches the release checksum and is signed with the release certificate. See [What setup does](#what-setup-does) and [Verify your download](#verify-your-download).
- **Signed only in CI.** Releases are built, signed and given build provenance by GitHub Actions; the signing key is an environment secret usable only from a version tag. See [docs/distribution.md](docs/distribution.md).

[docs/security.md](docs/security.md) describes the model and its limits, including what the relay operator can and cannot do. To report a vulnerability, open a [private security advisory](https://github.com/sweetheart-dev/secondphone/security/advisories/new) instead of a public issue.

## Self-host the relay

The public relay at `relay.sp.log8.kr` is free to use. To run your own, with Go installed:

```sh
cd relay
GOOS=linux GOARCH=amd64 go build -o secondphone-relay ./cmd/secondphone-relay
./secondphone-relay -domain sp.example.com -listen :443
```

Point `sp.example.com`, `relay.sp.example.com` and `*.sp.example.com` at the server as **DNS only**. A CDN proxy would end TLS in front of the phone, so don't use one. In the app, enter `relay.sp.example.com:443` under Settings → **Network** → **Relay address (host:port)** and tap **Save & Restart**. The phone's address changes to the new domain, so connect your assistants again. `relay/cmd/fakephone` checks a deployment end to end from any computer.

Limits and abuse handling (defaults are in brackets):

| Flag | What it does |
|---|---|
| `-max-conns` [4096], `-max-conns-per-ip` [64] | Concurrent TCP connections, total and per client IP |
| `-max-streams` [64], `-max-streams-per-ip` [8] | Concurrent connections to one phone, total and from one IP |
| `-max-phones` [2000] | Phones online at once |
| `-registrations-per-ip-hour` [10] | New device keys accepted from one IP per hour |
| `-idle` [2m] | Close a forwarded connection after this long with no bytes |
| `-deny-file` | Blocked device IDs, one per line. Reloaded on `SIGHUP` and every 30 s; denied phones are cut off at once |
| `-abuse-email`, `-security-email` | Contacts on the page at `https://sp.example.com` and in its `/.well-known/security.txt` |

## Repository layout

| Path | What |
|---|---|
| `app/` | Android app and the Go server that runs on the phone |
| `relay/` | Pass-through relay server, plus the phone-side tunnel and certificate client |
| `bin/`, `lib/` | `secondphone` setup CLI |
| `docs/` | Security model, network design and images |
| `SKILL.md` | Optional skill that teaches an agent to set up and use SecondPhone |

Documents under `app/` come from DroidPod and still describe its Tailscale transport in places. Where they differ from this README, this README and `docs/` describe SecondPhone.

## Roadmap

- One-shot recipes for popular apps. The first ones are in [`recipes/`](recipes/README.md): `kakao_share_send` and `notification_summary` ship inside the app (0.4.6) and run with `phone_recipe_run`, checked on one phone (Galaxy S24+, Android 17, KakaoTalk 26.11.0 with the Korean interface); historical timings are in [`docs/benchmarks.md`](docs/benchmarks.md). Opening a link or sharing into an app: `phone_intent`. Saved scripts (`phone_scripts`, `phone_run_script`) work today
- Volume-key emergency stop
- Approve new connections with a button on the phone (no code to type)
- Faster screen reading and an optional Shizuku mode
- 32-bit ARM phones and a Windows-tested setup command

## Credits

SecondPhone started from [DroidPod](https://github.com/HyunSeob/droidpod) by HyunSeob (MIT). Its accessibility bridge, MCP tools and OAuth flow are the foundation of this app. We replaced the Tailscale transport with a pass-through relay and phone-owned certificates, and added the one-command setup.

## License

[MIT](LICENSE)
