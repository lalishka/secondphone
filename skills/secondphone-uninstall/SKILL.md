---
name: secondphone-uninstall
description: Use when the user wants to remove, uninstall, disconnect or clean up SecondPhone, its app, its permissions, its AI connector registrations, the Mac agent LaunchAgent, or a self-hosted relay. Triggers include "세컨폰 지워줘", "공폰 연결 끊어", "remove SecondPhone", "uninstall the phone app", "커넥터 다 지워".
---

# Remove SecondPhone

Removing the app deletes the phone's key. A reinstall gets a new address and every AI must pair again. Tell the user this once before removing the phone app.

## Steps

1. Show the plan first, always: `secondphone uninstall [--agents] [--phone] [--relay] --dry-run`.
   - `--agents`: Claude Code, Codex and agy entries, and the Mac agent LaunchAgent (stopped, plist moved aside; its key stays).
   - `--phone`: over adb, switches off the accessibility service (other services stay on), withdraws notification access and the battery exemption, then `pm uninstall`. Without adb, it prints the taps for the phone.
   - `--relay`: the Lightsail relay that `secondphone relay deploy` recorded on this computer.
   - No target flag means `--agents` and `--phone`.
2. Read the plan to the user, including the list of things only they can do (Muse, ChatGPT, claude.ai/Duet, Pickle connectors, and Revoke on the phone).
3. Run it after the user agrees: `secondphone uninstall ...` asks before removing; `--yes` skips the question. Pass `--yes` only when the user said to remove exactly that.
4. Several phones over adb: add `--serial`. Confirm with the user which phone it is before `--phone`.

Never delete `~/Library/Application Support/SecondPhoneMac` or clear app data on your own. Details: docs/uninstall.md.
