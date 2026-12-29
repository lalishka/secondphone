---
name: secondphone
description: Use when the user mentions SecondPhone or their second phone and it is not yet clear which task it is. Triggers include "세컨폰", "공폰", "second phone", "secondphone".
---

# SecondPhone

Use an arm64 phone running Android 8.0 or newer. Android 8 requires SecondPhone 0.5.0 or later. Remote screen locking needs Android 9 or newer. On Android 8 through 10, ask the owner to tap **Enable screenshots** on Home again after a pause or app restart.

Pick the skill for the task and read it. All four live in `skills/` of https://github.com/sweetheart-dev/secondphone.

| Task | Skill |
| --- | --- |
| Install, check, pause, resume, use the phone | `skills/secondphone-setup/SKILL.md` |
| Connect Claude Code, Codex, agy, Muse, Pickle, ChatGPT or Duet | `skills/secondphone-connect/SKILL.md` |
| Remove the app, permissions, connectors or relay | `skills/secondphone-uninstall/SKILL.md` |
| Public relay or your own on AWS Lightsail | `skills/secondphone-relay/SKILL.md` |

Quick reference: `npx -y github:sweetheart-dev/secondphone#v0.4.17 setup --usb --agent claude` sets up a phone over USB (`--no-claude` skips Claude Code), `--wifi` pairs over Wi-Fi only when there is no cable, `--phone-only` (advanced, not recommended: Play Protect blocks the browser install on most phones with Google Play) prints the taps for a phone without USB debugging, `secondphone resume` resumes after Pause (the `phone_resume` tool only if the user switched on **Resume by an AI** on the phone, off by default), and `secondphone -h` lists every command.
