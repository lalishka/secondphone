---
name: secondphone-connect
description: Use when the user wants to connect, add, re-register or switch an AI (Claude Code, Codex, agy, Meta Muse, Pickle, ChatGPT, Claude Duet) to their SecondPhone, wants Claude Code to control the phone from anywhere, or sees "another secondphone address", "Needs authentication", 401 or "No MCP URL found". Triggers include "Claude 에 폰 붙여줘", "Codex 에서 폰 쓰게", "커넥터 추가", "connect my phone to ChatGPT".
---

# Connect an AI to SecondPhone

One phone, many AIs: each AI gets its own connector to the same MCP URL and is approved once on the phone.

## Steps

1. Get the URL. In order: the user's `--url` (Home tab → MCP URL), the phone over adb, or the address saved by an earlier `setup`. `secondphone status` shows what is known.
2. Preview: `secondphone connect --agent <name> --dry-run`.
3. Run `secondphone connect --agent <name> [--url <MCP URL>]`. Names: `claude`, `codex`, `agy`, `muse`, `pickle`, `chatgpt`, `duet`; several with commas.
   - `claude`: `claude mcp add --transport http secondphone <url> -s user`. Then the user runs `/mcp` → **secondphone** → **Authenticate**.
   - `codex`: `codex mcp add secondphone --url <url>`, then `codex mcp login secondphone`.
   - `agy`: `agy mcp add --type http secondphone <url>` (saved in `~/.gemini/config/mcp_config.json`).
   - `muse`, `pickle`, `chatgpt`, `duet`: the command prints the screens to tap. Read them to the user one at a time. Only the user can add a connector in those apps.
4. The consent page asks for a code. The user taps **Connect a new AI** on the phone's Home tab and types the code. Never read, print or store the code.
5. Verify: ask the AI to call `phone_status`. `connect` already checks that the phone answers 401 with OAuth metadata; a message about not reaching the phone means it is offline, not that the entry failed.

## Claude Code from anywhere (recommended)

The phone is reached through the relay, so Claude Code works from any network once registered and signed in. Tokens refresh by themselves (access 30 days, refresh 90 days from last use), so sign-in happens once. With the owner's Mac agent pinned on the phone and an allow rule for Claude Code, connect with the owner link URL (`https://<phone>/k/<key>/mcp`) and no code is needed (docs/design/owner-auto-approval.md). The key in that URL is a secret: never print it.

## When it goes wrong

- "already has another secondphone address": a different phone is registered under that name. For a second phone, keep the first and add `--name <phone2>`. To replace it, remove the old entry with the command the error names (only after the user says so), then connect again.
- `claude mcp list` shows "Needs authentication": step 3's sign-in has not happened yet.
- Request `phone:read` first and `phone:control` only when the user wants the phone operated.

Guides per AI: docs/agents/<name>.md.
