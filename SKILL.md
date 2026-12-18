---
name: secondphone
description: Use when the user wants to set up, check, or connect SecondPhone, a spare Android phone that an AI controls over MCP, or asks to use their second phone (send a KakaoTalk message, read notifications, open an app on the spare phone). Triggers include "set up my second phone", "세컨폰 세팅해줘", "공폰 연결", "폰으로 카톡 보내줘".
---

# SecondPhone

SecondPhone turns a spare Android phone into a remote MCP server. The phone connects out to a relay and terminates TLS itself, so the relay can't read traffic.

## Set up a phone

Pick the path from what the user has.

**Phone plugged in over USB (preferred, almost no taps):**

```sh
npx github:sweetheart-dev/secondphone doctor        # what is missing
npx github:sweetheart-dev/secondphone setup         # install, grant permissions, wait online, register Claude Code
```

- If `adb devices` shows `unauthorized`, ask the user to tap **Allow** on the phone. If it still fails, restart adb with `adb kill-server; adb start-server`.
- If doctor reports accessibility enabled but not bound, another automation tool holds UiAutomation, usually a mobile-mcp helper. Run `setup --fix`, or stop that tool. Don't use mobile-mcp or `uiautomator dump` on a SecondPhone device.
- Never uninstall the app or clear its data. That changes the phone's address and issues a new certificate.

**No computer:** send the user the latest APK from https://github.com/sweetheart-dev/secondphone/releases/latest. Tell them to open the app and turn on, in order, **Allow restricted settings**, **Accessibility**, and **Notification access**, then wait for **Online**.

## Connect an assistant

The app and `setup` print the MCP URL `https://<phone-id>.sp.log8.kr/mcp`.

- Claude Code: `claude mcp add --transport http secondphone <url> -s user`, then `/mcp`, then **Authenticate**.
- Meta Muse: add a remote MCP connector with the URL and grant read and control.
- Chat agents such as Pickle: the user taps **Copy setup prompt** in the app and pastes it into the chat.
- Approval always needs the 6-digit code shown on the phone. If the user lets you enter it, read it from the phone yourself. Never print it or store it.

## Use the phone well

- Call `phone_status` first. If it reports paused or locked, tell the user.
- Batch known sequences in one `phone_script` call instead of many single taps. It is several times faster.
- Before sending a message, confirm the exact chat room. If two rooms share a name, ask the user which one.
- Protected apps (banking, wallet, password managers) are off-limits by design. Don't try to work around them.

## Verify

- `curl https://<phone-id>.sp.log8.kr/health` returns `{"ok":true,"service":"secondphone"}`.
- The certificate subject equals the phone host: `openssl s_client -connect <host>:443 -servername <host>`.
- An MCP request without a token returns 401.
