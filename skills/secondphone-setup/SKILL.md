---
name: secondphone-setup
description: Use when the user wants to set up, check, pause or resume SecondPhone, an Android phone the user chose for an AI to use over MCP, or asks to use their second phone (send a KakaoTalk message, read notifications, open an app on that phone). Triggers include "set up my second phone", "세컨폰 세팅해줘", "공폰 연결", "폰으로 카톡 보내줘".
---

# SecondPhone

SecondPhone turns an Android phone into a remote MCP server. The phone connects out to a relay and terminates TLS itself, so the relay can't read traffic. The Android package is `dev.sweetheart.secondphone`.

## Before you start

- **The phone is the user's choice.** Any arm64 Android 9+ phone they own or are authorized to use. A spare or dedicated phone is the recommendation, not a requirement: say so once, then work with the phone they picked.
- **Summarize the risks once**, before the first setup or connection, in a few sentences: accessibility and notification access let an approved assistant read the screen and notifications and act in every app that is not protected, including sending messages from the signed-in accounts; some apps' terms restrict automation and that responsibility is the user's; the relay cannot read traffic but its operator sees IP addresses and timing (`docs/security.md`); an AI with control can resume after **Pause**. Use **Revoke** in the app to disconnect it completely. The full list is "Know the risks" in the README. When the user then asks you to go ahead, go ahead. Don't repeat the summary or ask again on later requests.
- **Consent stays with the user and the platform.** Android's permission prompts, the pairing code, the consent page, **Protected apps** and **Pause** are the user's decisions. Never work around them, and never hide what setup or an assistant did.

## Set up a phone

Set the phone up over a USB cable. Every command has `-h`; `secondphone -h` lists them all.

**Phone plugged in over USB (the way to install, almost no taps).** Needs Node.js 20+ and an arm64 phone on Android 9+ with USB debugging on. adb is downloaded from Google if missing.

```sh
npx -y github:sweetheart-dev/secondphone#v0.4.4 doctor                         # read-only: what is missing
npx -y github:sweetheart-dev/secondphone#v0.4.4 setup --dry-run                # what setup would do, no changes
npx -y github:sweetheart-dev/secondphone#v0.4.4 setup --usb --agent claude     # install, permissions, wait until live, register the AI
```

- `--agent` takes `claude`, `codex`, `agy` (registered for the user) and `muse`, `pickle`, `chatgpt`, `duet` (setup prints the steps to add a connector). Repeat it or use commas. Without `--agent`, setup registers Claude Code as before.
- **USB debugging off:** walk the user through it one step at a time. Developer options: Galaxy: Settings → About phone → Software information → tap **Build number** 7 times; Pixel and most others: Settings → About phone → tap **Build number** 7 times. Then USB debugging: Galaxy: Settings → **Developer options** (at the bottom) → **USB debugging**; Pixel: Settings → System → **Developer options** → **USB debugging**. On the phone, in **Allow USB debugging?**, tick **Always allow from this computer** and tap **Allow**. When setup finds no phone it prints the same steps.
- **The phone charges but is not found and no box appears:** the cable may charge only. Ask for the cable that came with the phone or another data cable, plugged straight into the computer, and **File transfer** in the phone's USB notification.
- **No cable at all:** `setup --wifi` (Android 11+, same Wi-Fi). Whether Play Protect lets an install over wireless debugging through is not confirmed on a phone yet.
- **`setup --phone-only` is advanced and not recommended.** It prints a QR code that downloads the APK in the phone's browser, but Google Play Protect blocks that install on most phones with Google Play (Galaxy included): "App blocked to protect your device", with only OK, because the app asks for accessibility ([Google's guidance](https://developers.google.com/android/play-protect/warning-dev-guidance)). An install over USB is not blocked. Offer it only for a phone without Play Protect.
- **Muse, Pickle, ChatGPT, Duet:** install over USB the same way with `--agent <name>`; setup ends with the MCP URL and the connector steps for that app.
- **Own relay:** `--relay self` adds the step to set Settings → Network → Relay address on the phone. Deploying a relay is skill secondphone-relay.
- `secondphone status` shows the phone, its address, and which CLI agents are registered, without changing anything.

- Several phones plugged in: add `--serial <serial>`.
- Show the user the `--dry-run` plan if they ask what setup changes. "What setup does" in the README lists every change on the computer and the phone, and how to undo each.
- After setup succeeds, adb is no longer needed: the user can unplug USB, or turn Wireless debugging off after `setup --wifi`. The phone is reached through the relay and must stay charged and connected to the internet. After a reboot the user has to unlock the phone once before Android starts SecondPhone again; don't promise how quickly it reconnects.
- With Claude Code installed, setup registers the phone in user scope as `secondphone` (`claude mcp add --transport http secondphone <url> -s user`). If `secondphone` already holds another phone, it is never overwritten: setup asks for a name, or uses `secondphone-2` (then `-3`, …) with no one at the terminal, and prints the name it used. The user then types `/reload-plugins` in the open Claude Code session and runs `/mcp`: a server added while a session is open does not show in it until reloaded. Only if it still does not show, a new session. `--no-claude` skips that: the `claude` command is not run and nothing is written to Claude Code. Use it when the user doesn't want the registration or Claude Code is not installed; without it, a missing Claude Code stops setup with an error at its last step.
- Registration gives no access. Pairing is always done by the user with a code from the phone (see below).
- `setup` installs the release of its own version (`#v0.4.4` installs 0.3.6; `--latest` takes the latest release), only when the phone has none or an older one, after checking it against `SHA256SUMS.txt` and checking that it is signed with the SecondPhone release certificate. To install a local file use `--apk <file>`; a `SHA256SUMS.txt` next to it is checked if present, and the same signer check applies.
- If `adb devices` shows `unauthorized`, ask the user to tap **Allow** on the phone. If it still fails, restart adb with `adb kill-server; adb start-server`.
- If doctor reports the accessibility setting enabled but the service not bound, and lists a **UiAutomation owner**, another automation tool (usually a mobile-mcp helper or `uiautomator`) is holding UiAutomation and Android can't bind SecondPhone's service meanwhile. Tell the user which tool it is and that the two can't operate the phone at the same time, then follow their choice: `setup --fix` stops that helper, or they keep the other tool and SecondPhone waits. Tools that don't hold UiAutomation don't conflict. The same applies in the other direction: starting such a tool on the phone can stop SecondPhone's service, so say so before you start one.
- `secondphone pause` opens the app over adb so the user can tap **Pause**; the CLI does not pause on its own.
- If doctor reports **Paused**, the user can tap **Resume** on the phone. Only at their request, use `secondphone resume [--serial SERIAL]` over adb (`phone_resume` works only if they switched on **Resume by an AI** on the phone). This restores access for all connected clients.
- If the MCP address can't be read from the phone any more, pass the known one with `--url https://<phone-id>.sp.log8.kr/mcp`.
- Don't uninstall the app or clear its data on your own. That deletes the phone's key, so the phone gets a new address and every client must pair again. If the user asks to remove SecondPhone, follow skill secondphone-uninstall.

**No computer (advanced, not recommended; Play Protect usually blocks it):** send the user `secondphone-v<version>.apk` from https://github.com/sweetheart-dev/secondphone/releases/latest. In the app's **Finish setup** screen they switch on **Notifications**, **Accessibility service**, **Notification access** and **Battery optimization**. On Android 13+ they first need **Open App Info** → **⋮** → **Allow restricted settings**. Then they wait for **Live · Relay** on the Home tab.

## Connect an assistant

The app's Home tab and `setup` show the MCP URL `https://<phone-id>.sp.log8.kr/mcp`. Adding or changing an AI is skill secondphone-connect (`secondphone connect --agent <name>`). In short:

- Claude Code: `secondphone connect --agent claude` (runs `claude mcp add --transport http secondphone <url> -s user`), then `/reload-plugins` in the open Claude Code session (a new session only if it still does not show) and `/mcp` → **secondphone** (or the name the command printed) → **Authenticate**.
- Assistants with custom connectors: add a remote MCP connector with the URL.
- Chat agents: the user taps **Copy setup prompt** on the Home tab and pastes it into the chat. `setup` prints a similar prompt.
- Over USB, `setup --usb` approves the sign-in itself: a short page opens in this computer's browser; the user presses **Approve on the phone instead** on the consent page in that same browser, and the command answers over adb (no code, no tap). A request from another browser is never approved this way. It stays armed 30 minutes; `secondphone approve` arms it again. If it reports approval over USB is not available, use the code or the number as below. `--wifi` and `--phone-only` always use them.
- Otherwise approval happens on a browser consent page and needs the pairing code or a tap on the number. The user taps **Connect a new AI** (새 AI 연결) on the phone's Home tab; the code is shown and valid for 10 minutes only. If it expired or the app restarted, they tap the button again. After 10 wrong codes pairing locks until the user unlocks it on the phone. Clients that are already connected stay connected. A script approval or owner sign-in page that asks for a code uses the same button. The user enters the code; never print it or store it.
- Request `phone:read` first and `phone:control` only when the user wants the phone operated. The user can approve a client as read-only.

## Several phones: the hub

- Every AI connects to one phone, the hub. The hub is an always-on spare phone (`sp1`), never the owner's main phone; a main phone joins behind it as `mp1`.
- Link a phone: plug in both and run `setup --usb` for the new one; it asks to tie it to the hub (yes by default, `--name sp2`, `--no-hub` keeps it separate). By hand: `npx -y github:sweetheart-dev/secondphone#v0.4.4 hub add --serial <phone> --hub-serial <hub> --name <name>`. Both need 0.3.4+; phones linked with 0.3.4 or 0.3.5 need `hub add` again.
- Reach it with `device: "<name>"`; no `device` = the hub. `phone_list` shows the names. `phone_resume` never goes through the hub.
- **Hub calls: 1 hour after opening** (Home → Access & Protection, on that phone, off by default) lets the hub reach it only for an hour after SecondPhone is opened; otherwise calls fail with `hub_window_closed`. Ask the owner to open the app; do not retry. The switch does nothing on the hub itself.
- A paused hub refuses calls for the phones behind it too (`server_paused`); `phone_status` still answers with `paused: true`. Resume on the hub itself.

## Use the phone well

- Call `phone_status` first. If paused, follow the resume guidance above. If locked, ask the user to unlock the phone.
- Batch known sequences in one `phone_script` call instead of many single taps. It is several times faster.
- Scripts follow the policy the user set under Settings → **Scripts**. Saving a script may need the user's approval through a link.
- Recipes are script files in `recipes/` (`recipes/kakaotalk/send.js` saved as `kakao_send`, `recipes/kakaotalk/read.js` as `kakao_read`, `recipes/system/notification_summary.js` as `notification_summary`). Each folder's `manifest.json` records the verification scope, app version and historical timings. The restricted KakaoTalk self-chat revision is mock-tested only and follows the earlier self-chat path. The sending recipes are on once saved (the owner can switch them off on the phone); `kakao_read` is off until the owner turns it on; never bypass the one-per-60-seconds and five-per-ten-minutes limit, search, or open any other room. Do not use KakaoTalk for setup verification. The notification summary was checked on a real phone. An unverified recipe is a draft and returns `recipe_unverified`. Nothing is saved automatically: run `secondphone recipes install` for the list, show the user the script, and save it with `phone_scripts` only after they approve. Otherwise use `phone_script`.
- Before sending a message, confirm the exact chat room. If two rooms share a name, ask the user which one.
- Follow each app's terms and the user's instructions about what to automate. Don't disguise automated actions as manual ones.
- Apps the user marked under **Protected apps** are off-limits: they can't be opened, read or touched, and their notifications are hidden. Don't try to work around them. Nothing is protected by default, so suggest protecting banking, wallet and password apps.
- Call `phone_release` when you are done with the screen.

## Verify

- `curl https://<phone-id>.sp.log8.kr/health` returns `{"ok":true,"service":"secondphone"}`.
- The certificate subject equals the phone host: `openssl s_client -connect <host>:443 -servername <host>`.
- An MCP request without a token returns 401.
