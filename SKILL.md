---
name: secondphone
description: Use when the user wants to set up, check, or connect SecondPhone, a spare Android phone that an AI controls over MCP, or asks to use their second phone (send a KakaoTalk message, read notifications, open an app on the spare phone). Triggers include "set up my second phone", "세컨폰 세팅해줘", "공폰 연결", "폰으로 카톡 보내줘".
---

# SecondPhone

SecondPhone turns a spare Android phone into a remote MCP server. The phone connects out to a relay and terminates TLS itself, so the relay can't read traffic. The Android package is `dev.sweetheart.secondphone`.

## Set up a phone

Pick the path from what the user has.

**Phone plugged in over USB (preferred, almost no taps).** Needs Node.js 20+, `adb` on `PATH`, and an arm64 phone on Android 9+.

```sh
npx github:sweetheart-dev/secondphone#v0.2.0 doctor             # read-only: what is missing
npx github:sweetheart-dev/secondphone#v0.2.0 setup --dry-run    # what setup would do, no changes
npx github:sweetheart-dev/secondphone#v0.2.0 setup              # install, grant permissions, wait until live, register Claude Code
```

- Several phones plugged in: add `--serial <serial>`.
- After setup succeeds, adb is no longer needed: the user can unplug USB, or turn Wireless debugging off after `setup --wifi`. The phone is reached through the relay and must stay powered and connected to the internet.
- Claude Code not installed: add `--no-claude`, or setup stops with an error at its last step. With Claude Code installed, setup registers the phone in user scope as `secondphone`.
- `setup` installs the latest release after checking it against `SHA256SUMS.txt` and checking that it is signed with the SecondPhone release certificate. To install a local file use `--apk <file>`; a `SHA256SUMS.txt` next to it is checked if present, and the same signer check applies.
- If `adb devices` shows `unauthorized`, ask the user to tap **Allow** on the phone. If it still fails, restart adb with `adb kill-server; adb start-server`.
- If doctor reports the accessibility setting enabled but the service not bound, another automation tool holds UiAutomation, usually a mobile-mcp helper. Run `setup --fix`, or stop that tool. Don't use mobile-mcp or `uiautomator dump` on a SecondPhone device.
- If doctor reports **Paused**, the user paused it. Ask them to tap **Resume** in the app; setup refuses to run while paused.
- If the MCP address can't be read from the phone any more, pass the known one with `--url https://<phone-id>.sp.log8.kr/mcp`.
- Never uninstall the app or clear its data. That deletes the phone's key, so the phone gets a new address and every client must pair again.

**No computer:** send the user `secondphone-v<version>.apk` from https://github.com/sweetheart-dev/secondphone/releases/latest. In the app's **Finish setup** screen they switch on **Notifications**, **Accessibility service**, **Notification access** and **Battery optimization**. On Android 13+ they first need **Open App Info** → **⋮** → **Allow restricted settings**. Then they wait for **Live · Relay** on the Home tab.

## Connect an assistant

The app's Home tab and `setup` show the MCP URL `https://<phone-id>.sp.log8.kr/mcp`.

- Claude Code: `claude mcp add --transport http secondphone <url> -s user`, then `/mcp` → **secondphone** → **Authenticate**.
- Assistants with custom connectors: add a remote MCP connector with the URL.
- Chat agents: the user taps **Copy setup prompt** on the Home tab and pastes it into the chat. `setup` prints a similar prompt.
- Approval happens on a browser consent page and always needs a pairing code. The user taps **Connect a new AI** (새 AI 연결) on the phone's Home tab; the code is shown and valid for 10 minutes only. If it expired or the app restarted, they tap the button again. After 10 wrong codes pairing locks until the user unlocks it on the phone. Clients that are already connected stay connected. A script approval or owner sign-in page that asks for a code uses the same button. The user enters the code; never print it or store it.
- Request `phone:read` first and `phone:control` only when the user wants the phone operated. The user can approve a client as read-only.

## Use the phone well

- Call `phone_status` first. If it reports paused or locked, tell the user.
- Batch known sequences in one `phone_script` call instead of many single taps. It is several times faster.
- Scripts follow the policy the user set under Settings → **Scripts**. Saving a script may need the user's approval through a link.
- Recipes are script files in `recipes/` (`recipes/kakaotalk/send.js` saved as `kakao_send`, `recipes/kakaotalk/read.js` as `kakao_read`, `recipes/system/notification_summary.js` as `notification_summary`). Each folder's `manifest.json` says whether a recipe was verified on a real phone, with which app version, and how long it took; these three were checked on one phone with the Korean KakaoTalk interface. An unverified recipe is a draft and returns `recipe_unverified`. Nothing is saved automatically: run `secondphone recipes install` for the list, show the user the script, and save it with `phone_scripts` only after they approve. Otherwise use `phone_script`.
- Before sending a message, confirm the exact chat room. If two rooms share a name, ask the user which one.
- Apps the user marked under **Protected apps** are off-limits: they can't be opened, read or touched, and their notifications are hidden. Don't try to work around them. Nothing is protected by default, so suggest protecting banking, wallet and password apps.
- Call `phone_release` when you are done with the screen.

## Verify

- `curl https://<phone-id>.sp.log8.kr/health` returns `{"ok":true,"service":"secondphone"}`.
- The certificate subject equals the phone host: `openssl s_client -connect <host>:443 -servername <host>`.
- An MCP request without a token returns 401.
